# Security Policy

## Supported Versions

Security support covers the [latest GitHub release](https://github.com/jonlabelle/nssm-redux/releases/latest) and the current `main` branch. Fixes land on `main` first and ship in tagged releases.

## Scope

`nssmr` installs and supervises programs as Windows services. Examples of security issues include privilege escalation, unintended command execution, unsafe handling of arguments or registry settings, and unintended file access or overwrites through logging. Go dependencies, GitHub Actions workflows, and published release assets are also in scope.

For issues involving configured executables, service accounts, or `AppEvents` hooks, explain how `nssmr` crosses a trust or privilege boundary.

## Reporting a Vulnerability

Submit security reports privately through GitHub's [Report a vulnerability](https://github.com/jonlabelle/nssm-redux/security/advisories/new) form. Include these details when available.

- The affected release or commit and the output of `nssmr version`.
- The Windows version and architecture, plus any settings needed to reproduce the issue.
- Steps to reproduce, expected and actual behavior, and the security impact.

For a release download, include the exact asset name and any mismatch with `SHA256SUMS.txt` from that release.

Test only on systems you own or are authorized to assess. Avoid disrupting services or accessing or modifying other people's data.

## What to Expect

The maintainer aims to acknowledge reports within three business days, provide weekly updates during triage and remediation, and explain any decision to decline a report.
