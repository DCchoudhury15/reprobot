# Tokens and who sees what

Every request to the service needs a token. The token decides which reports a person can read.

## Make a token

```sh
reprobot token alice >> tokens
```

You see this on the screen:

```text
token for alice (shown once, keep it secret):
...
```

A new line goes into the file `tokens`. It has the name and a hash of the token. The hash cannot be turned
back into the token, so the file holds no secret.

`serve` reads the file only when it starts. Restart it after every change.

A name can have letters, digits and `.`, `_`, `@`, `-`. It can have up to 64 characters.

## Two kinds of tokens

| Kind | Line in the file | Can read |
|---|---|---|
| Reporter | `alice HASH` | Only the reports sent with this token |
| Maintainer | `bob HASH curl,libxml2` | Every report for these projects |
| Maintainer of everything | `carol HASH *` | Every report |

`reprobot token` always makes a reporter. To make a maintainer, open the file and write the project ids at the
end of the line, with commas and no spaces between them.

Every token can **send** a report for every project.

## What a reporter cannot see

- A report from someone else looks like a report that does not exist. Both give the answer 404.
- The list of duplicates shows only the reporter's own reports. So nobody learns that another person found the
  same bug.

Reports that came [from GitHub](github-app.md) have no token. Only maintainers can read them here.

## How many reports a token may send

A token can send 20 reports in one hour. More than that gives the answer 429, and the header `Retry-After` says
how many seconds to wait.

Change the number with `serve --reports-per-hour 50`. With `0` there is no limit. The count is in the database,
so a restart does not reset it.

## Remove a token

Delete its line and restart `serve`. The reports stay, and maintainers can still read them.

## Without tokens

If you start `serve` without `--tokens`, everybody who can reach it can read everything. So it then only accepts
an address on your own computer.

If you have a proxy in front that already checks who the user is, you can allow it with `--insecure-no-auth`.
