# Security policy

envpin holds passwords, API keys and private notes. We take security reports seriously.

## Supported versions

| Version | Security fixes |
| --- | --- |
| Latest 1.x release | Yes |
| Older releases | No. Upgrade to the latest release. |
| Builds from `main` or from a branch | No. Use them for testing only. |

Check your version with `ep show version`.

## Report a vulnerability

**Do not open a public issue, pull request or discussion for a security problem.**

Report it privately in one of these ways:

1. **Preferred:** open a private advisory on GitHub:
   <https://github.com/kernelv5/envpin/security/advisories/new>
2. **Email:** `connect@kernelv5.com` (encrypt the message if you can, and ask us for our key first).

Please include:

- the ep version (`ep show version`), the operating system and the install method,
- the steps to reproduce, with the commands and their output,
- the impact you expect (what an attacker could read, change or run),
- a proof of concept, if you have one. Use test values such as `s3cr3t-value`. Never send real
  secrets, real tokens or the contents of a real data file.

## Our response

These times are targets, not guarantees. We are a small project.

| Step | Target |
| --- | --- |
| Acknowledge your report | 3 business days |
| First assessment and severity | 7 days |
| Fix or mitigation for critical and high issues | 30 days |
| Fix for other issues | 90 days |
| Public advisory and release | When the fix is available, coordinated with you |

We keep you informed during the process. We credit you in the advisory unless you ask us not to.
We request a CVE through the GitHub advisory when the issue needs one.

## Scope

In scope:

- the `ep` binary: the CLI, the server, the REST API, the web UI and the MCP endpoint,
- the install scripts (`scripts/install.sh`, `scripts/install.ps1`),
- the release process: archives, checksums and cosign signatures,
- documentation that tells users to do something unsafe.

Out of scope:

- vulnerabilities in third-party dependencies that do not affect envpin. Report those to the
  upstream project. Tell us if the issue does affect envpin.
- attacks that need administrator or root rights on the server machine, or the master key, when no
  envpin flaw is needed. The limits of this kind are listed in
  [docs/security.md](docs/security.md#known-limitations). You may still open a normal issue to
  suggest a hardening change.
- denial of service by flooding the server with valid requests,
- social engineering, phishing, and physical access,
- findings from automated scanners that you have not confirmed with a working proof of concept,
- problems in forks, or in versions listed as unsupported above.

## Good-faith research

We welcome research that follows this policy. Test only your own envpin installation. Do not access,
change or delete data that belongs to others. Stop as soon as you have shown the issue, and report it.

Thank you for helping keep envpin users safe.
