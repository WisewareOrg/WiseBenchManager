# Souschef

**Souschef tells you how healthy a product is.** It brings the data and files of every build and every test into one place, and turns them into insight you can improve the product with.

It is named for the cook who checks each plate before it leaves the kitchen. Jenkins does the cooking and [bakery](https://github.com/jsmith212/bakery) keeps the pantry; Souschef watches both, and writes nothing to either. Builds and tests do not depend on it: if it is down, they carry on.

## Run it

You need Docker with its compose plugin, a Jenkins that Souschef may read, and, for the build caches, a bakery.

1. Copy `deploy/example.env` to a place outside the repository that only you can read, and fill it in. [Settings](#settings) says what each line does. Needed are the database's password, in two lines, the three lines of Jenkins, and one way to sign in.
2. Start Souschef and its database:

   ```
   export COMPOSE_ENV_FILES=/path/to/souschef.env
   docker compose -f deploy/docker-compose.yaml up -d --build
   ```

3. Open `http://127.0.0.1:18090` and sign in. Every run that Jenkins still holds is listed at once; what was in it follows, run by run.

Every `docker compose` command below needs `COMPOSE_ENV_FILES` too. If Souschef does not come up, `docker compose -f deploy/docker-compose.yaml logs souschef` says why, and names the setting where one is missing or wrong.

Souschef runs as user 1000 and group 100 on a read-only root filesystem, and the published port can be reached from this machine alone. What it records is in the database, whose files are in the volume `db-data`. `/healthz` says whether Souschef itself is up, whatever Jenkins and bakery are doing.

To let other machines in, put a proxy with HTTPS in front of the port, as [Signing in](#signing-in) says.

### Settings

All settings are environment variables in that one file. The database's container is given the three `POSTGRES_` ones and no other. Nothing can be set in the pages, and the browser never gets to see a setting but the two public addresses. After a change, run the `up` command again. A value with a space or a sign such as `$`, `&` or `#` stands in single quotes.

| Variable | Meaning | Default |
|---|---|---|
| `DB_URL` | the PostgreSQL database, `postgres://user:password@host:5432/name`. A character such as `/` or `@` in the password is written as in any address, `%2F` or `%40` | required |
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | what the database's container is made with at its first start, and only then; `DB_URL` names the same | required |
| `JENKINS_URL`, `JENKINS_USER`, `JENKINS_PASSWORD` | Jenkins as the server reaches it, and an account there that can read; an API token does as the password | required |
| `JENKINS_PUBLIC_URL` | Jenkins as people reach it, for the links to it; `http://` or `https://` | `JENKINS_URL`, without a user and password in it |
| `BAKERY_URL` | bakery as the server reaches it; without it nothing is known of the caches | unset |
| `BAKERY_ORG` | the organisation in bakery to read; the server signs in there with bakery's no-password account | required with `BAKERY_URL` |
| `BAKERY_PROJECTS` | the projects to read, separated by commas or spaces. Of each, the caches of the kinds `sstate` and `downloads` are read, and no other | all of the organisation |
| `BAKERY_PUBLIC_URL` | bakery as people reach it, for the links to it; `http://` or `https://` | `BAKERY_URL`, without a user and password in it |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID` | the OpenID Connect provider people sign in with, and Souschef's name there | unset |
| `OIDC_CLIENT_SECRET` or `OIDC_CLIENT_SECRET_FILE` | the secret agreed with the provider, or a file that holds it | unset |
| `OIDC_ALLOWED_GROUPS` | the groups let in, separated by commas | everyone the provider signs in |
| `SOUSCHEF_PUBLIC_URL` | Souschef as the browser reaches it, with nothing behind the host; required with a provider | unset |
| `SOUSCHEF_DEV_LOGIN` | `1` turns on the no-password account: whoever can reach the address gets in | off |
| `SOUSCHEF_LISTEN` | the address that Souschef listens at without a container. In the container it is always port 18090, and the line `ports` of the compose file says where that can be reached | `127.0.0.1:18090` |

A file that a setting names has to be in the container. Mount it with a compose file of your own, and give that with a second `-f` in every command:

```yaml
services:
  souschef:
    volumes:
      - /path/to/secret:/run/secrets/souschef:ro   # OIDC_CLIENT_SECRET_FILE=/run/secrets/souschef
```

User 1000 or group 100 has to be able to read it.

**That file is the copy of your settings.** Keep it, with the files it names and any compose file of your own, and Souschef is set up again on another machine by the same commands. A newer version takes an older copy: a setting that it does not know is ignored. The database is copied [apart from it](#a-copy-of-what-it-recorded).

### A newer version

Get the new source, and run the `up` command again. Souschef brings its tables up to date when it starts; an older version does not start on them, so [make a copy](#a-copy-of-what-it-recorded) before. Where a version records something new, it reads the runs again that Jenkins still has.

### An update that was cut off

If Souschef is cut off while it brings its tables up to date, it does not start again, and its log says `Dirty database version N`. Nothing recorded is lost. Stop Souschef and open the database:

```
docker compose -f deploy/docker-compose.yaml stop souschef
docker compose -f deploy/docker-compose.yaml exec db sh -c 'psql -U "$POSTGRES_USER" "$POSTGRES_DB"'
```

Clear the mark, with the number before N in the place of `M`, and start Souschef again:

```sql
UPDATE schema_migrations SET version = M, dirty = false;  -- if N is 1: DELETE FROM schema_migrations;
```

If the log then says that something `already exists`, the update had been applied whole. Clear the mark once more, now with N itself in the place of `M`. If N was 1, the table is no longer empty by then, so the same line works.

### A copy of what it recorded

Jenkins deletes old runs, so the database is the only place that still has them. This makes a copy while Souschef runs; it is as the database stood at one moment, and holds no sign-ins:

```
docker compose -f deploy/docker-compose.yaml exec -T db sh -c 'pg_dump -Fc -U "$POSTGRES_USER" --exclude-table-data=sessions "$POSTGRES_DB"' > souschef.dump
```

This puts it back, on the old volume or a new one:

```
docker compose -f deploy/docker-compose.yaml stop souschef
docker compose -f deploy/docker-compose.yaml exec -T db sh -c '
  export PGUSER="$POSTGRES_USER"
  dropdb --if-exists putback &&
  createdb -T template0 putback &&
  pg_restore --single-transaction -d putback &&
  dropdb --if-exists "$POSTGRES_DB" &&
  psql -d template1 -c "ALTER DATABASE putback RENAME TO \"$POSTGRES_DB\""' < souschef.dump
docker compose -f deploy/docker-compose.yaml start souschef
```

The copy goes into a database of its own first, so there has to be room for both, and a copy that is damaged costs nothing: the command fails and the present figures stay. Souschef is stopped then; `docker compose -f deploy/docker-compose.yaml start souschef` starts it on them. After a cut, run the same command again. A copy from an older Souschef is brought up to date at the start. Runs recorded after the copy are taken from Jenkins again, as far as it still has them.

The copy holds the figures of every project in readable form, so keep it where only you can read it. Souschef makes none by itself: how often is yours to decide.

### A new major version of PostgreSQL

Updates within the major version of PostgreSQL that the compose file names need nothing of you. A new major version cannot read the files of the one before, and its container does not start on a volume that holds them. When the compose file of a newer Souschef names one, or you want to move by yourself:

1. Make a copy with the old version, as above.
2. In the compose file, see that the new image is there, and give the volume a new name, `db-data-19` for example, in both places where it stands. Then run the `up` command. PostgreSQL begins with an empty database, and the old volume stays as it is.
3. Put the copy back, as above.
4. Once all is there, delete the old volume: `docker volume rm souschef_db-data`.

Until then the way back is the old compose file.

## Signing in

Souschef speaks plain HTTP. Where people sign in through a provider, put a proxy with HTTPS in front; the provider and `SOUSCHEF_PUBLIC_URL` must use HTTPS, except on the machine itself. With the no-password account alone it is your choice, and without HTTPS whoever can listen on the network can read along. [`SECURITY.md`](SECURITY.md) says what Souschef protects and what it leaves to you.

Souschef asks who you are itself, so whoever reaches it past a proxy is asked too. Only `/healthz` and the sign-in answer without a session, and the server does not start unless a provider or the no-password account is set. A session ends some hours after it began (SRS046<!-- Longest sign-in -->), sooner when it is not used (SRS048<!-- Unused sign-in -->), and on "Sign out"; an open page counts as use. The [requirements](docs/requirements/README.md) have both times. Sessions are kept in the database, under a hash of what the browser holds, so a restart of the server ends none. While the database cannot be reached, whoever is signed in stays so and can sign out, and nobody new can sign in. Signing out here does not sign out at the provider.

At the provider, register a confidential client with the authorization code flow, PKCE (S256), the scopes `openid profile groups` and the redirect address `<SOUSCHEF_PUBLIC_URL>/auth/callback`. Souschef reads the claim `groups` from the ID token and from UserInfo, and lets nobody in of whom it cannot tell the groups, also when `OIDC_ALLOWED_GROUPS` is not set: one of the two must have a list, which can be empty, and neither may say that the groups are to be had elsewhere (`_claim_names`). Some providers, Authelia among them, send `null` for a person in no group; give that person one. For a private certificate authority, mount its certificate and name it in `SSL_CERT_FILE`, which goes into the file of settings like the others. A proxy in front must pass on the `Host` header and must not buffer `/api/live`.

## What it shows

The menu at the side leads to each page and folds to a column of icons; on a phone it is behind the button beside the title. At its end stand the ways to Jenkins and to bakery.

- **Live** shows each unfinished run with its builds and tests: how far each is, which step or test is on now, how many tests have failed so far, and what a waiting part waits for. Under them stand the runs in Jenkins' queue, what each machine works on or why it is offline, the space that each build cache takes and can still take, which opens to what each piece of software takes of it, and that of the images Jenkins keeps.
- **Builds** lists, for each project and kind of machine, the past builds, the newest first. A run that failed before any build or test of it started has one row, under every kind of machine of its project; one that ended like that without failing has none. Above the list stands how long each build of a product took. It keeps up by itself when a run ends.
- **Insights** shows, for each project and kind of machine, the measured values with the least room left to their limits, the tests that pass least often, and the values whose limit is zero, over the last weeks up to the latest run with a test (SRS021<!-- Least reliable tests first -->). A value or test opens to every past run, with the reason of each failure. A picture of every test in every run tells a bad run from a bad test.
- **Tests** shows, for each project and kind of machine, the latest result of each set of tests and under it every past test run: how each of its tests ended, how long each took, and how many failed or passed. One with failures opens to them and their reasons.
- **Images** shows, for each project and kind of machine, the installed size of the image that each past build made and how much it changed, what takes the space in the newest one, and the images that differ from the one before. An image opens to the software that was added, removed, or has another version or size. Sizes come from what the build leaves (below); an image without them is a gap.
- **Caches** shows, for each project and kind of machine, the software that the builds make again and what that costs in an average run, where recent runs count more, and how much of what each past build looked for it found in the build caches.
- **The page of a run** opens from Live while the run goes on and has an address of its own once it is over, `/runs/<job>/<run>`. It shows when each build and test run waited, what for, and when it ran; for the one that is chosen, what it does now, with what the test that is on has printed, and each of its tests in the order they ran, with the reason of each failure, and how much room each measured value left to its limits. A test opens from there, from the bar of its time or from a value it measured: its full name and file, its place, when it began, how long it took, what it measured, and the way to its line in the log. A build that is over shows, a tab at a time, when each step ran with the processor and memory in use, what it found in the build caches and what it made again, the software in each image with what changed since the one before, and its warnings; why a step failed stands above. Below are the files the run kept and its whole log, for as long as Jenkins has them, and so is the way to the run in Jenkins, at the top.

A page keeps up by itself. When Souschef, Jenkins or a build cache does not answer, it says since when, and keeps what it last showed; when figures cannot be kept, it says why.

Beside each commit stands the first line of its message, as Jenkins prints it when it checks the commit out. Jenkins prints all that comes before the first empty line, joined with spaces. So for a commit without an empty line after its first line, the lines that follow are shown too.

## What the pipeline tells it

Souschef reads facts from Jenkins and does not infer them from names. Which step failed, and when a stage is over, comes from the stage data, so Jenkins needs the plugin `pipeline-rest-api`. Three things come from the pipeline.

1. **The plan.** As the first thing a run does it prints one console line, `souschef-plan {...}`, declaring for each lane (a parallel branch: a board type, a variant) its steps in order:

   ```
   souschef-plan {"v":2,"lanes":[{"lane":"a","steps":[
     {"id":"build","kind":"build","label":"Build","runs_on":"builder"},
     {"id":"unit","kind":"test","label":"Unit tests","runs_on":"builder","after":["build"]}]}]}
   ```

   `kind` is `build` or `test`, and a step of any other kind is not shown; `label` is what the page calls the step; `runs_on` is the Jenkins agent label it needs; `after` lists the steps it follows (default: the one above), and a step runs unless one of those failed. Unknown fields are ignored. Steps are matched to what ran by order within each kind. A run that declares nothing is shown under what Jenkins and pytest call things.

   A build step can say what it makes:

   ```
   "makes": [{"name": "core-image-base", "image": true, "files": ["build/out/*.wic.bz2"]},
             {"name": "update-bundle", "image": false, "files": ["build/out/*.raucb"]}]
   ```

   `name` is the product whose build times are followed: the name of its recipe. Name every product, an update bundle too, since only a named one is kept off the list of software that is made again. `image` says that Yocto records what is in it; an update bundle has no such record, so it is `false`. `files` are the archived files that are this product, and count as built images whatever `image` says; a `*` stands for any part of a name between two `/`. Without `makes`, the products are the recipes whose image tasks ran, or else the label of the step, and nothing is known of which files are images.
2. **Test results.** pytest output on the console, and Jenkins' JUnit report once the suite has finished (it names every test and its time).

   A test hands on what it measured with pytest's `record_property`, each figure a property of its own, and `junit` passes them on with `keepProperties: true`. A number `x` beside an `x_max` is a measured value with that limit; `x_min` is a least value:

   ```python
   record_property("back_s", 28.7)
   record_property("back_s_max", 60)
   record_property("requirement", "SRS012")
   ```

   This one is shown as "back", 28.7 s of 60 s at most. A number without either limit is not shown. `requirement` names the requirement behind the test's limits; `x_max_requirement` or `x_min_requirement`, where there is one, goes before it. The unit is the ending of the name, `_s` for seconds or `_mb` for MB; any other name has none. A limit that is no finite number counts as not recorded, and an `x` that is none is left out. Two values of one test that differ only in their unit, `run_s` and `run_mb`, have one name, so their histories mix: name them apart.

   A test run whose lane built nothing says which commit the image it tests was built from: it prints `board_commit=<40 digits>` on a line of its own. The last such line counts.

3. **What a build leaves.** BitBake's console output names every task with its time, the layers, how many outputs the caches lacked and which were made again, so nothing more is needed for that (the `timestamps` option must be on). What is in the image, and processor and memory use, come from files the pipeline archives as `records/<lane>.tar.gz`: Yocto's `buildstats` and `buildhistory/images`, both of them text. A second build of the same lane in one run is `<lane>~2`; a build inside a test has none.

   ```groovy
   sh '''
       mkdir -p records
       cd build
       tar czf "../records/$MACHINE.tar.gz" "tmp-$MACHINE/buildstats" buildhistory/images
   '''
   archiveArtifacts artifacts: "records/${MACHINE}.tar.gz", allowEmptyArchive: true
   ```

   Why something was made again and what depends on what cannot be told from those. For that the archive holds two more files at its root, made from BitBake's own signature files (`*.sigdata.*`):

   - `signatures.txt`: the path of each signature file, one a line. The path names the recipe, which the file itself does not.
   - `signatures.zst`: the contents of those files, unpacked, one after the other in that order, and packed together with zstd in a window of at most 32 MB (`--long=25`).

   They are BitBake's own files, so that a pipeline needs only a few lines of shell and no program that knows their form; Souschef distils them. They are packed together because each is nearly the same as the next, so that they take far less space than as BitBake packs them, each by itself.

   ```sh
   rm -f "build/tmp-$MACHINE"/cache/bb_cache_SiggenRecipeInfo.dat*
   find "build/tmp-$MACHINE/stamps" -name '*.sigdata.*' -delete
   # in the build's environment, its output kept off the run's log: bitbake -S none <targets>
   cd build
   find "tmp-$MACHINE/stamps" -name '*.sigdata.*' | sort > signatures.txt
   xargs zstd -dqc < signatures.txt | zstd -q --long=25 > signatures.zst
   ```

   `bitbake -S none <targets>` writes the signatures of all tasks; a normal build writes only a few. It comes after the build, because only then is each task's unified hash settled. What was there before goes first: BitBake removes no old signature file, and does not notice that its cache of the recipes for `-S` is out of date. Files that are damaged, or that do not fit the list, count as not recorded.

## Develop

[`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) says how Souschef is built and why, [`docs/TESTING.md`](docs/TESTING.md) what each kind of test covers, and [`docs/README.md`](docs/README.md) lists every document.

### Start it for working on it

`mise install` brings the tools, the packages of the pages and the generated code. Then, with the PostgreSQL server [below](#test-it) and in front of a mock Jenkins and bakery:

```
npm --prefix frontend run build
go -C backend run ./internal/mock/serve 127.0.0.1:18191   # the mock; the rest goes into a second shell

export DB_URL='postgres://postgres@127.0.0.1:5433/postgres?sslmode=disable' SOUSCHEF_DEV_LOGIN=1
export JENKINS_URL=http://127.0.0.1:18191/jenkins JENKINS_USER=reader JENKINS_PASSWORD=secret
export BAKERY_URL=http://127.0.0.1:18191/bakery BAKERY_ORG=org
go -C backend run ./cmd -pages ../frontend/build
```

Souschef is then at `http://127.0.0.1:18090`. With settings of your own in place of the `export` lines, it reads a real Jenkins: `set -a; . /path/to/souschef.env; set +a`.

To see each change of the pages at once, sign in there first, and run `npm --prefix frontend run dev` beside it; the browser sends the same cookie to both ports. After a change to `boundary/openapi.yaml` or to the SQL of the storage, run `npm --prefix frontend run generate`.

### Test it

The server's tests need Docker and a PostgreSQL server, on which each makes a database of its own:

```
docker run -d --name souschef-test-db -p 127.0.0.1:5433:5432 -e POSTGRES_HOST_AUTH_METHOD=trust postgres:18-alpine
export TEST_DB_URL='postgres://postgres@127.0.0.1:5433/postgres?sslmode=disable&pool_max_conns=4'
```

```
go -C backend test ./...      # the server, whole against a mock Jenkins and bakery, and the readers
npm --prefix frontend test    # the pages' own functions
npm --prefix frontend run check      # svelte-check
npm --prefix frontend run test:pages    # each page in a browser, with the server's answers mocked
npm --prefix frontend run test:system   # the built pages on the built server; DB_URL names an empty database
```

Tests write the data they need. [`docs/CI.md`](docs/CI.md) has the checks that a change has to pass.
