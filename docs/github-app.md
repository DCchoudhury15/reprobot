# Take reports from GitHub

GitHub has a form for private security reports. reprobot can take reports from there and write the verdict back
as a comment.

!!! warning "Not tested with GitHub itself yet"

    This part is tested with example messages from GitHub's documentation and with a stand-in for GitHub. It has
    not run with a real GitHub App yet.

You need a running [service](service/index.md) that GitHub can reach over HTTPS.

## How it works

1. Someone files a private report on your repository.
2. GitHub sends a message to reprobot.
3. If the report has a `reprobot` block, reprobot checks it. If not, reprobot does nothing.
4. reprobot writes the verdict as a comment on the report.

The comment looks like this:

```markdown
**reprobot: REPRODUCED_AS_CLAIMED**

`crashed in 3 of 3 runs, as claimed`

- Tested: `jq` at `c9a51565214e`, profile `asan`
- Crash: `address` `heap-buffer-overflow` in `decToString`, signature `37277a998609`
- Runs: 3 of 3 crashed

Full result: https://reprobot.example.org/reports/a16476f7-4620-4cd7-8a32-4ae19d6efb87
```

## What the reporter writes

The reporter puts the [repro.yaml](write-a-report.md) and the input files into the text of the report, each in its
own block:

````markdown
```reprobot
version: 1
project: jq
commit: c9a51565214eece8f1053089739aea73145bfd6b
profile: asan
run:
  cmd: ["bin/jq", ".", "poc/num.json"]
files:
  - num.json
claim:
  sanitizer: address
  kind: heap-buffer-overflow
```

```reprobot-file num.json
LTEwRS0xMDAwMDAwMDAxCg==
```
````

The second block holds the file as base64. This command makes it:

```sh
base64 -w0 num.json
```

If the file is plain text, you can paste it as it is. Then write `text` after the name:

````markdown
```reprobot-file num.json text
-10E-1000000001
```
````

A report on GitHub can have up to 65,535 characters, so the files must be small.

## Set it up

### 1. Register a GitHub App

On GitHub, open Settings, then Developer settings, then GitHub Apps. Make a new App with these values:

| Setting | Value |
|---|---|
| Permission | Repository security advisories: read and write |
| Event | Repository advisory |
| Webhook URL | `https://YOUR-ADDRESS/v1/github/webhook` |
| Webhook secret | A random text with 16 characters or more |

Make a private key for the App and download it. Write down the client ID. Then install the App on your
repository.

### 2. Tell reprobot about it

Save the webhook secret in a file. Then add these options to the commands that you already use:

```sh
reprobot serve ... \
  --github-webhook-secret github-webhook-secret \
  --github-app-id CLIENT_ID --github-app-key github-app.pem

reprobot worker ... \
  --github-app-id CLIENT_ID --github-app-key github-app.pem \
  --public-url https://reprobot.example.org
```

| Option | What it is for |
|---|---|
| `--github-webhook-secret` | Turns on the address for GitHub. reprobot uses the secret to check that a message is really from GitHub. |
| `--github-app-id`, `--github-app-key` | Lets reprobot write comments. |
| `--public-url` | Adds a link to the full result. |

For GitHub Enterprise Server, also set `--github-api-url` on both.

### 3. Check the project file

reprobot finds the project by its `repo` address. For the repository `curl/curl`, one project file must have
`repo: https://github.com/curl/curl.git`. If no file has it, or two files have it, the report is ignored.

## Good to know

- **If the block has a mistake,** reprobot writes a comment that says what is wrong. The reporter must then file a
  new report. reprobot does not read later changes and comments.
- **If GitHub does not take the comment,** reprobot tries again, up to 8 times. The result is on the result page in
  any case.
- **GitHub's way to write these comments is new.** It is a public preview and works only for public repositories.
  The author of a comment must be a collaborator on the report, a security manager or an admin of the repository.
- **Only maintainer tokens** can read these reports in the service.
- **Checking a fix and searching for the commit** cannot be asked for from GitHub yet.
