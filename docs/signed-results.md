# Prove a result to others

You can sign a result. Then other people can check that it really comes from you, and that nobody changed it.
They do not have to run the report again.

## 1. Make a key

```sh
reprobot keygen keys/
```

This writes two files:

| File | What to do with it |
|---|---|
| `keys/signing.key` | Keep it secret. It makes signatures. |
| `keys/signing.pub` | Give it to everyone. It checks signatures. |

It also prints the id of the key. `keygen` never replaces a key that is already there.

## 2. Sign a result

```sh
reprobot run --project project.yaml --sign-key keys/signing.key repro.yaml > result.json
```

`result.json` now holds the full result and the signature. With `--fix` or `--bisect`, the whole answer is
signed.

## 3. Check it

Anyone with your public key can run this:

```sh
reprobot verify --key signing.pub result.json
```

```text
good signature by key 067524e338791f926f62c6e43aadcdf0002edf56cde8717a5f6f3906b9ec8fe5
REPRODUCED_AS_CLAIMED for jq at c9a51565214eece8f1053089739aea73145bfd6b (profile asan, reproducer 4b255ea5928ab4845944878ef3eaaf41970cb2f964beca468183d25448a3464e)
```

It also prints the full result as JSON. If the signature is wrong, it prints an error and the exit code is 1.

## What the signature covers

- The verdict and the reason.
- What was tested: the project, the commit, the profile and the exact image.
- The *reproducer hash*. This is a code made from `repro.yaml` and all its files. If one byte changes, the code
  changes.
- The output of every run.

It does not prove that the computer was honest. Whoever has the private key can sign anything. So keep the key
away from other people, and away from the machine that runs the reports if you can.

## In the service

The workers can sign every result, or a separate program can do it on another machine. See
[Sign every result](operations.md#sign-every-result).

??? note "Check it with other tools"

    The file is a [DSSE](https://github.com/secure-systems-lab/dsse) envelope with an Ed25519 signature. Other
    tools that know DSSE can check it too. The payload types are:

    - `application/vnd.reprobot.result+json`
    - `application/vnd.reprobot.fix+json`
    - `application/vnd.reprobot.bisect+json`
