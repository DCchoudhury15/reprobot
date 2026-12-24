# reprobot service

The guide for the service is now split into short pages:

| You want to | Read |
|---|---|
| Set it up | [Set up the service](service/index.md) |
| Decide who can read what | [Tokens and who sees what](tokens.md) |
| Send a report with curl | [Send a report over HTTP](send-a-report.md) |
| Take private reports from GitHub | [Take reports from GitHub](github-app.md) |
| Sign results, add workers, clean up | [Keep it running](operations.md) |
| Look up a request or a field | [HTTP API](reference/api.md) |
| Look up an option | [Commands](reference/cli.md) |

The same pages are on the web: https://dcchoudhury15.github.io/reprobot/service/

## GitHub App

To have a report checked, put the `repro.yaml` and the files it lists into the text of the report, each in its own block:

````markdown
```reprobot
version: 1
project: tinyparse
commit: 5e1f...
profile: asan
run:
  cmd: ["bin/tinyparse", "poc/input.bin"]
files:
  - input.bin
claim:
  sanitizer: address
  kind: heap-buffer-overflow
  frame: parse_header
```

```reprobot-file input.bin
yEFBQUFBQUFB...
```
````

A `reprobot-file` block holds the file as base64 (`base64 -w0 input.bin`). For plain text, write
`reprobot-file NAME text` and paste the file as it is. [Take reports from GitHub](github-app.md) has the rest.
