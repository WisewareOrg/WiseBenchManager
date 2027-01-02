# Security

## Reporting a vulnerability

Report it privately through GitHub's
[private vulnerability reporting](https://github.com/WisewareOrg/WiseBenchManager/security/advisories/new)
(Security, Advisories, Report a vulnerability). Please do not open a public issue for it.

## Threat model

Souschef reads a Jenkins and a bakery with accounts of its own, keeps what it read in a database, and shows it to people who have
signed in. It changes nothing in Jenkins or in the build caches. How it is built is in [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

### What is worth protecting

- The figures, logs and files of every project.
- The credentials: the passwords for Jenkins and the database, and the secret agreed with the provider.
- The sign-ins of the people who use it.

### Where trust ends

| Boundary | What crosses it |
|---|---|
| Browser and Souschef | Anybody who reaches the address can ask anything. Only `/healthz` and the sign-in answer without a sign-in |
| Souschef and Jenkins | Text and files that come from whatever a build or a test wrote, so none of it is trusted |
| Souschef and bakery | The names and sizes of the files in the build caches |
| Souschef and the provider | Who somebody is, and in which groups. The provider is trusted in that |
| Souschef and its database | Everything that is recorded, and the sign-ins. The compose file publishes no port for it |
| The server and the operator's copies | The settings with their secrets, and the copies of the database |

### Threats and what stands against them

| Threat | Mitigation |
|---|---|
| Somebody without a sign-in gets data, or uses a made-up or an old one | SRS016<!-- Nothing without a sign-in -->. A sign-in ends by signing out (SRS045<!-- Signing out -->), by its age (SRS046<!-- Longest sign-in -->) and by going unused (SRS048<!-- Unused sign-in -->). It is a random text that cannot be guessed |
| Somebody whom the operator has not allowed signs in | SRS056<!-- Only the named groups --> and SRS057<!-- Groups that cannot be read -->. The no-password account is off unless the operator turns it on (SRS018<!-- Sign-in without a password -->); then whoever reaches the address is in |
| Another website uses the sign-in of somebody who visits it | SRS077<!-- Other websites -->. A request from another website that could change something is refused. The browser sends the cookie along only when such a website leads the person to a page of Souschef (`SameSite=Lax`), and that website cannot read the page. No script can read the cookie (`HttpOnly`). No page lets itself be shown inside another website (`frame-ancestors 'none'`), so nobody is led to press something in it unawares. After a sign-in, one gets to an address of Souschef and to no other |
| A log, the name of a test or a kept file carries a script | SRS078<!-- Scripts in data and files -->. The pages show text as text. The log is sent as plain text that a browser may not take for anything else (`nosniff`), and a kept file only as a download |
| A made-up address reaches something else in Jenkins, the database or the server | SRS079<!-- Nothing beyond what is there to see -->. Only recorded runs, and the files recorded for them, are asked for in Jenkins. The database gets values as parameters, never as part of a query. Of its own disk, Souschef hands out only the folder of the pages |
| A credential shows in a page, an error or the log | SRS080<!-- Credentials -->. No answer has a place for one. The user and the password in an address are left out of every link and of the source of a project, and no error holds a password |
| Somebody who sees the database or a copy of it signs in with what is there | SRS080<!-- Credentials -->. Only a hash of a sign-in is stored, and the README's copy holds none |
| A link leads somewhere else, or runs a script | SRS075<!-- From a run to the CI server -->, SRS076<!-- From the build caches to their server --> and SRS078<!-- Scripts in data and files -->. The links to Jenkins and bakery are made from the operator's settings, which have to begin with `http://` or `https://`. The names in them are encoded, and nothing that a build printed is part of one |
| Souschef, or somebody through it, damages a build cache or a run | SRS014<!-- Caches left unchanged --> and SRS086<!-- CI server left unchanged -->. It sends Jenkins nothing but questions, and bakery beside them only its own sign-in. An account for Jenkins that can only read holds even if Souschef is taken over |
| A damaged or huge archive stops Souschef | SRS083<!-- Trouble that stays where it is -->. No more of an archive and of its signatures is unpacked than `maxUnpacked` and `maxSigned` in `backend/internal/records` allow. What is damaged counts as not recorded. A run that cannot be read does not hold up the others |
| Jenkins, bakery or the database hangs or cannot be read | SRS083<!-- Trouble that stays where it is -->. Every question has a time limit, and an answer of Jenkins or bakery that makes no sense counts as none. A download that stalls holds up only whoever asked for it |
| Souschef is taken over through a fault in it | Its container runs as an ordinary user on a read-only root filesystem |
| A dependency has a known vulnerability | The [checks](docs/CI.md) fail every change as long as it is there. Renovate proposes the updates |

### What is left to the operator

- **HTTPS.** Souschef speaks HTTP. Where people sign in through a provider, it asks for an `https://` address and needs a proxy in
  front of it that has one. Without HTTPS, whoever can listen on the network can read everything and take over a sign-in.
- **The settings and the copies.** The file of settings holds credentials, and a copy of the database holds the figures of every
  project in readable form. Who may read them is for the operator to see to.
- **The way to Jenkins, bakery and the database.** Over an `http://` address, the password for Jenkins crosses the network readable.
  The address of the database in the example has no encryption (`sslmode=disable`), since both containers are on one machine.

### What is accepted

- **Whoever is signed in sees every project.** There are no roles.
- **A group that is taken from somebody counts at the next sign-in**, so at the latest when the one they have ends by its age.
- **What a build prints is shown.** If a build writes a secret into its log or a file, Souschef shows it as Jenkins does.
- **The size of an answer from Jenkins or bakery has no limit**, only its time. Either of them, or a build with an enormous log, can
  use up the memory of Souschef. The container then starts it again.
- **A sign-in that was ended can count again** in one case: somebody signs out while the database cannot be reached, and Souschef is
  stopped before it can be reached again. It then counts until its time is over, for whoever kept a copy of the cookie.
