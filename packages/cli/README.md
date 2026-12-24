# @authway/cli

Accounts, access tokens and sign-ins for an agent or a pipeline that builds an
application on [Authway](https://github.com/iyulab/authway). A person allows it
once; no dependencies, Node 22 or later.

```bash
npm install --global @authway/cli   # or, without installing: npx @authway/cli <command>

authway connect --url https://api.example.com --name "Build agent"
authway account create bot@example.com --group Admins
authway token --client <client_id> --account bot@example.com
```

`authway --help` lists the commands. What an agent can and cannot do, and the same
with plain requests, is in
[Access for an agent](https://github.com/iyulab/authway/blob/main/docs/api/agent-access.md).

- What a command answers is on stdout (JSON, or the bare token or address), what it
  says to the person on stderr. It exits with 1 when it did not work.
- The credential is kept in `~/.authway/credentials.json` (`AUTHWAY_HOME` for
  another directory, `--profile` for more than one), readable by you alone where the
  system has such permissions. It ends on the day the owner chose.
- `token` prints an access token. Mind where that output is kept.
