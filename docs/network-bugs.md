# Bugs that need a server

Some bugs only show when the program talks to a server, for example a bug in curl. A run has no network. So
you describe a small server in `repro.yaml`, and reprobot plays it.

## An example

An old version of curl freed the same memory twice when an HTTP proxy said no. This report plays the proxy:

```yaml title="repro.yaml"
version: 1
project: curl
commit: 9d0869d234b3be9d23a290df17f0893a22d56132
profile: asan
run:
  cmd: ["bin/curl", "-x", "http://127.0.0.1:8080", "-p", "dict://127.0.0.1", "gopher://127.0.0.1", "telnet://another"]
  repeat: 3
  servers:
    - port: 8080
      steps:
        - read: headers
        - send: connect_503.bin
files:
  - connect_503.bin
claim:
  sanitizer: address
  kind: double-free
```

The server waits on port 8080. When curl connects, it reads the request. Then it sends the file
`connect_503.bin`, which holds the answer "503".

```text
state:     REPRODUCED_AS_CLAIMED
reason:    crashed in 3 of 3 runs, as claimed

crash:     address double-free
```

## The steps

Each step does one thing. The steps run from top to bottom, and start again from the top for every new
connection.

| Step | What the server does |
|---|---|
| `read: line` | Waits until the program sent a full line. |
| `read: headers` | Waits until the program sent an empty line, as at the end of HTTP headers. |
| `read: any` | Waits until the program sent anything. |
| `send: FILE` | Sends a file from your `files` list. |
| `sleep_ms: 500` | Waits half a second. The most is 10000. |
| `close: true` | Tells the program that no more data will come. |

After the last step, the server waits until the program closes the connection.

## Rules

- The program must connect to `127.0.0.1`. There is no other address to reach.
- You can use up to 4 servers with up to 64 steps each. Each one needs its own port.
- The servers speak plain TCP. They cannot do TLS, and they cannot answer in a way that depends on what the
  program sent.
- You only give data. None of your code runs in the server.

Every run gets its own servers, so the runs do not disturb each other.
