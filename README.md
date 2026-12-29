# NSSM Redux

[![CI](https://github.com/jonlabelle/nssm-redux/actions/workflows/ci.yml/badge.svg)](https://github.com/jonlabelle/nssm-redux/actions/workflows/ci.yml)
[![Latest release](https://img.shields.io/github/v/release/jonlabelle/nssm-redux?label=release)](https://github.com/jonlabelle/nssm-redux/releases/latest)

<p align="center"><img src="./docs/images/nssm-redux-logo.svg" alt="NSSM Redux" width="120" /></p>

`nssmr` runs existing programs as Windows services. It is a command-line Go port of the [Non-Sucking Service Manager (NSSM)](https://nssm.cc).

## Download

Download Windows binaries and read the release notes on the [latest GitHub release page](https://github.com/jonlabelle/nssm-redux/releases/latest).

| Platform                    | Filename                                                                                                               |
| --------------------------- | ---------------------------------------------------------------------------------------------------------------------- |
| Windows x64 (Intel and AMD) | [`nssmr-windows-amd64.zip`](https://github.com/jonlabelle/nssm-redux/releases/latest/download/nssmr-windows-amd64.zip) |
| Windows ARM64               | [`nssmr-windows-arm64.zip`](https://github.com/jonlabelle/nssm-redux/releases/latest/download/nssmr-windows-arm64.zip) |

In PowerShell, run `Get-FileHash .\nssmr-windows-amd64.zip -Algorithm SHA256` for the x64 ZIP, or substitute the ARM64 filename. Compare the hash with the matching entry in [`SHA256SUMS.txt`](https://github.com/jonlabelle/nssm-redux/releases/latest/download/SHA256SUMS.txt) from the same release.

## Quick start

Try `nssmr` with Windows' built-in `ping.exe`. The demo service pings your own computer at `127.0.0.1` until you stop it.

1. Extract `nssmr.exe` from the downloaded ZIP to a permanent folder. Open PowerShell as Administrator and change to that folder. Windows uses this copy of `nssmr.exe` to run the service.
2. Install and start the demo service, then check its status.

   ```powershell
   .\nssmr.exe install NssmrDemo "$env:SystemRoot\System32\ping.exe" /t 127.0.0.1
   .\nssmr.exe start NssmrDemo
   .\nssmr.exe status NssmrDemo
   ```

   By default, `install` configures the service to start at boot under `LocalSystem`. `status` prints `SERVICE_RUNNING` once the service starts.

3. Stop and remove the demo service when you're done.

   ```powershell
   .\nssmr.exe stop NssmrDemo
   .\nssmr.exe remove NssmrDemo
   ```

For your own service, provide a service name and the full path to your executable, followed by any arguments your program needs.

```text
.\nssmr.exe install <service-name> "<executable-path>" [arguments...]
```

For arguments that contain spaces, follow the [argument quoting examples](https://github.com/jonlabelle/nssm-redux/blob/main/docs/command-reference.md#arguments-and-quoting).

## Documentation

- [Command and settings references, compatibility, and source builds](https://github.com/jonlabelle/nssm-redux/blob/main/docs/README.md)
- [Changelog](CHANGELOG.md)
- [MIT License](LICENSE)
