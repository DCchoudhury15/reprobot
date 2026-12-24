# Is it a duplicate?

Two people often report the same bug. reprobot gives every crash two short codes, so you can see if two
reports are about the same one.

| Code | Made from |
|---|---|
| **Signature** | The kind of crash and the first 3 functions of your project in it |
| **Crash line** | The function where it crashed and the text of that line of code |

Compare them like this:

| Signature | Crash line | What it means |
|---|---|---|
| same | same | A duplicate. |
| same | different | Maybe two bugs. They crash on two different lines of the same function. |
| different | | Two different crashes. |

## An example

libxml2 had these two bugs. Both crash in the same function, with the same functions before it, so both have
the signature `2d093e7202494122`. But they crash on different lines:

| Bug | Crash line |
|---|---|
| CVE-2025-49795 | `switch (eval->type) {` |
| CVE-2025-49796 | `if ((node->ns == NULL) || (node->ns->prefix == NULL))` |

They are two bugs with two fixes. The crash line shows it.

## Where you see it

**On the command line,** the signature is in the output, with the text it was made from:

```text
signature: 37277a99860961d5
           heap-buffer-overflow|decToString|decNumberToString|jvp_literal_number_literal
```

With `--json` you also get the crash line, in the fields `site` and `site_text`.

**In the [service](service/index.md),** you do not have to compare anything. Every report shows a list of its
duplicates and a list called "Same stack, different line". Each list has up to 100 reports. A reporter sees
only their own reports there, so nobody learns what others found.

## Good to know

- Line numbers are not part of the codes. They change with every commit. So the same bug has the same codes at
  another commit, as long as the function names and that line stay the same.
- Functions of the C library and of the sanitizer are left out.
- If reprobot cannot read the line of code, there is no crash line. Then the signature alone decides.
- The same bug can crash in two different places. Then it has two signatures, and reprobot does not see that
  they belong together.
