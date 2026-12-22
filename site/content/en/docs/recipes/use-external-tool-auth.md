---
title: Use External-Tool Auth
linkTitle: External-Tool Auth
weight: 74
description: Delegate request auth to a local helper executable.
---

External-tool auth is for organizations that already have a credential helper,
request signer, SSO command, or token refresh program. Restish asks the helper
to prepare auth for the request instead of trying to own those credentials
itself.

Config shape:

```jsonc
{
  "apis": {
    "vendor": {
      "base_url": "https://api.vendor.test",
      "profiles": {
        "default": {
          "auth": {
            "type": "external-tool",
            "params": {
              "commandline": "./scripts/sign-request"
            }
          }
        }
      }
    }
  }
}
```

Restish asks before it first runs an external tool and remembers the approval
by the SHA-256 of the command line. If the command line changes, you must
approve it again.

The prompt needs a terminal. For scripts, CI, and agents, review the command
and approve it ahead of time:

```bash
restish api auth approve myapi
```

This prints each external-tool command of the profile with its hash and
records the approval without running the command. Add `--rsh-profile <name>`
for a non-default profile. Approvals are stored in
`external-tool-approvals.json` next to the Restish config file.

Only a literal `commandline` can be approved this way. If it comes from an
`env:` or `command:` source, approve it at the interactive prompt.

Set `omitbody=true` for helpers that may see binary request bodies. The
external-tool auth wire format is compatible with Restish v1 and sends `body`
as JSON text, so binary payloads should be omitted or represented by a digest
that your helper can verify separately.

Set `cachettl=10m` (any duration) when the helper adds the same headers to every
request of a host, such as a credential helper: Restish runs it once and reuses
its headers until they expire or the API answers `401`, instead of starting it
for every request. Leave it unset for helpers that sign each request.

Use this when another program owns credentials, signing, or token refresh. Keep
the helper small and auditable, because it runs locally with the same access as
your shell. The [Authentication guide](/docs/guides/authentication/) explains
where external tools fit alongside built-in auth types.

Related: [Authentication](/docs/guides/authentication/), [Auth Reference](/docs/reference/auth/), [Config Command](/docs/reference/config-command/), [Security Design](/docs/contributing/design-records/).
