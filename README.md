# Souschef

**Souschef tells you how healthy a product is.** It brings the data and files of every build and every test into one place, and turns them into insight you can improve the product with.

It is named for the cook who checks each plate before it leaves the kitchen. Jenkins does the cooking and [bakery](https://github.com/jsmith212/bakery) keeps the pantry; Souschef watches both, and writes nothing to either. Builds and tests do not depend on it: if it is down, they carry on.

The bench runner this repository once held is at the tag `v0.10.0`; its deprecated decision records are in [`docs/decisions/`](docs/decisions/README.md), the first being [ADR 0001 rev 3](docs/decisions/0001-implement-the-runner-on-pytest.md).

## Run it

```
SOUSCHEF_ENV_FILE=/path/to/souschef.env docker compose -f deploy/docker-compose.yaml up -d --build
```

This starts Souschef on `127.0.0.1:18090` and its PostgreSQL database, which keeps what it recorded in a volume. The settings file is a filled-in copy of `deploy/example.env`, kept outside the repository; both containers read it.

Without containers, against a database of your own:

```
SOUSCHEF_ENV_FILE=/path/to/souschef.env sh start.sh
```

`start.sh` installs, generates and builds what is missing, then serves on `127.0.0.1:18090`. It needs node, go and sqlc, which `mise install` brings. `deploy/example.env` lists the settings. All of them are environment variables; the server reads them and the browser never sees them.

| Variable | Meaning | Default |
|---|---|---|
| `DB_URL` | the PostgreSQL database, `postgres://user:password@host:5432/name` | required |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | what the database's container is made with; `DB_URL` names the same | |
| `JENKINS_URL`, `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins, read access | required |
| `JENKINS_PUBLIC_URL` | Jenkins as the browser reaches it ("Open in Jenkins") | `JENKINS_URL` |
| `BAKERY_URL` | bakery as the server reaches it; unset hides cache data | unset |
| `BAKERY_PUBLIC_URL` | bakery as the browser reaches it | `BAKERY_URL` |
| `BAKERY_ORG`, `BAKERY_PROJECTS` | the org to read, and its projects (default all); the server signs in with bakery's no-password account | |
| `SOUSCHEF_RECORDS_DIR` | a folder of `<job>/<number>/<lane>.tar.gz` for runs that archived none | unset |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID` | the OpenID Connect provider people sign in with, and Souschef's name there | unset |
| `OIDC_CLIENT_SECRET_FILE` or `OIDC_CLIENT_SECRET` | a file with the secret agreed with the provider, or the secret | unset |
| `OIDC_ALLOWED_GROUPS` | the groups let in, separated by commas | everyone the provider signs in |
| `SOUSCHEF_PUBLIC_URL` | Souschef as the browser reaches it; required with a provider | unset |
| `SOUSCHEF_DEV_LOGIN` | `1` turns on the no-password account: whoever can reach the address gets in | off |

`-listen` gives another address and `-pages` another folder of built pages. The container (`Dockerfile`) is built with `docker build -t souschef .`; it runs as 1000:100 on a read-only root filesystem, listens on port 18090 and keeps nothing on disk. `/healthz` says whether the app itself is up, whatever Jenkins and bakery are doing.

### An update that was cut off

Souschef brings its tables up to date when it starts. If it is cut off in the middle of that, it does not start again, and its log says `Dirty database version N`. Nothing recorded is lost. Stop Souschef and open the database:

```
docker compose -f deploy/docker-compose.yaml stop souschef
docker compose -f deploy/docker-compose.yaml exec db sh -c 'psql -U "$POSTGRES_USER" "$POSTGRES_DB"'
```

Clear the mark, with the number before N in the place of `M`, and start Souschef again:

```sql
UPDATE schema_migrations SET version = M, dirty = false;  -- if N is 1: DELETE FROM schema_migrations;
```

If the log then says that something `already exists`, the update had been applied whole. Clear the mark once more, now with N itself in the place of `M`. If N was 1, the table is no longer empty by then, so the same line works.

## Signing in

Souschef asks who you are itself, so whoever reaches it past a proxy is asked too. Everything but `/healthz` needs a session, and the server does not start unless a provider or the no-password account is set. A session ends after 12 hours, after 2 hours unused, on "Sign out", and when the server restarts; an open page counts as use. Signing out here does not sign out at the provider.

At the provider, register a confidential client with the authorization code flow, PKCE (S256), the scopes `openid profile groups` and the redirect address `<SOUSCHEF_PUBLIC_URL>/auth/callback`. Souschef reads the claim `groups` from the ID token and from UserInfo. The provider and `SOUSCHEF_PUBLIC_URL` must use HTTPS, except on the machine itself. For a private certificate authority, mount its certificate and name it in `SSL_CERT_FILE`. A proxy in front must pass on the `Host` header and must not buffer `/api/live`.

## What it shows

A Jenkins run has no page. Its stages become **builds** (the BitBake work of an image stage) and **test runs** (one pytest session each), listed and addressed on their own and linked to each other:

- **Bench**: each machine and what it is doing, a timeline, and where each target stands.
- **Builds** and **Tests**: lists, then a page for one build or one test run. A test run shows its tests as a tape, the failures with their reasons, and the output of the selected test as it is printed. A finished build shows its time, recipes and setup, and its image when the run kept the files for it (below).
- **Images**: the files builds archived, with how the image fared on the tests of its own run.
- **Caches**: what bakery holds and how builds used it.

The side list groups a running run's parts, what has finished, what is running and what is still to come.

## What the pipeline tells it

Souschef reads facts from Jenkins and does not infer them from names. Three things come from the pipeline.

1. **The plan.** As the first thing a run does it prints one console line, `bench-plan {...}`, declaring for each lane (a parallel branch: a board type, a variant) its steps in order:

   ```
   bench-plan {"v":2,"lanes":[{"lane":"a","steps":[
     {"id":"build","kind":"build","label":"Build","runs_on":"builder"},
     {"id":"unit","kind":"test","label":"Unit tests","runs_on":"builder","after":["build"]}]}]}
   ```

   `kind` is `build` or `test`, and a step of any other kind is not shown; `label` is what the page calls the step; `runs_on` is the Jenkins agent label it needs; `after` lists the steps it follows (default: the one above), and a step runs unless one of those failed. Unknown fields are ignored. Steps are matched to what ran by order within each kind. A run that declares nothing is shown under what Jenkins and pytest call things.
2. **Test results.** pytest output on the console, and Jenkins' JUnit report once the suite has finished (it names every test and its time).
3. **What a build leaves.** BitBake's console output names every task with its time, the layers and what the cache lacked, so a build page needs nothing from the pipeline (the `timestamps` option must be on). What is in the image, and processor and memory use, come from files the pipeline archives as `records/<lane>.tar.gz`: Yocto's `buildstats`, `buildhistory/images` and the `latest` files of `buildhistory/packages`, all of them text. A run that archived none says so. A second build of the same lane in one run is `<lane>~2`.

   ```groovy
   sh '''
       mkdir -p records
       cd build
       { ls -d "tmp-$MACHINE/buildstats" buildhistory/images; find buildhistory/packages -name latest; } |
           tar czf "../records/$MACHINE.tar.gz" -T -
   '''
   archiveArtifacts artifacts: "records/${MACHINE}.tar.gz", allowEmptyArchive: true
   ```

## How it works

`backend/` is a Go server (`cmd/` starts it) on the standard library, with `go-oidc` and `oauth2` for signing in; the pages, in `frontend/`, are static files it serves, drawn in the browser from what it answers. Its packages: `upstream` reads Jenkins and bakery; `console` says which step printed each line; `bitbake` is the one reader of BitBake's output; `steps` and `runs` find the builds and test runs in it; `records` and `builds` put together what finished builds did and compare them; `live` keeps everything current and takes ended runs in; `store` keeps the past in PostgreSQL; `web` answers the browser; `signin` stands in front of it; `words` names things.

`boundary/openapi.yaml` is the contract between the two. The Go types (`oapi-codegen`) and the pages' types and calls (`orval`) are generated from it by `npm run generate` and are not tracked. The event stream sends the same types.

One loop reads Jenkins every 3 s (the annotated console from a byte offset, the stage data, machines, queue) and holds the result in memory; requests read from there. Changes are pushed to the browser over one event stream. A run that is over is read once; its console is read again only when someone opens a log or a test's output. A second loop stores every run that has ended, with its state, in the database, so it stays known after Jenkins deletes it. The logs and files stay in Jenkins. When Jenkins stops answering, the last data stays on screen with a notice saying what is unreachable and how old the data is.

## Develop

```
sh generate.sh                # installs and generates; `mise install` does this too
npm --prefix frontend run generate   # after a change to boundary/openapi.yaml
npm --prefix frontend test    # the pages' own logic
npm --prefix frontend run check      # svelte-check
go -C backend test ./...      # the server, whole against a mock Jenkins and bakery, and the readers
sh scripts/ci-pages.sh        # opens every page in a browser against the same mock; DB_URL names an empty database
```

The server's tests need a PostgreSQL server, on which each makes a database of its own:

```
docker run -d --name souschef-test-db -p 127.0.0.1:5433:5432 -e POSTGRES_HOST_AUTH_METHOD=trust postgres:18-alpine
export TEST_DB_URL='postgres://postgres@127.0.0.1:5433/postgres?sslmode=disable&pool_max_conns=4'
```

The queries of the storage are the SQL files in `backend/internal/store/query`, and its tables the numbered ones in `migrations` beside them. `sqlc` makes the Go code from both, untracked. A migration that has been merged is never edited.

Tests write the data they need. For `npm --prefix frontend run dev`, sign in at `127.0.0.1:18090` first; the browser sends the same cookie to both ports.
