<p align="center">
  <a href="gui-parity.md">← GUI Feature Parity</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="architecture.md">Architecture →</a>
</p>

---

# Build and Release

Run the commands from the repository root. Use the minimum Go version declared in [go.mod](../go.mod) or a newer version.

## Build and test

The `build` task writes a host binary to `bin/`. The `build-windows` task writes `dist/nssmr-windows-amd64.exe` and `dist/nssmr-windows-arm64.exe`.

For VS Code, use **Terminal → Run Task** to run the [workspace tasks](../.vscode/tasks.json).

### Windows

Use PowerShell 7 or newer.

```powershell
.\build.ps1 -Task test,build
.\build.ps1 build-windows
```

The script stores Go caches in `.gocache/` and `.gomodcache/` inside the repo. Run `.\build.ps1 help` for the full task list.

### Linux and macOS

Use GNU `make` and a POSIX shell.

```bash
make test
make build
make build-windows
```

Service installation, control, and runtime supervision require Windows.

## Windows version metadata

Windows cross-builds and release binaries embed VERSIONINFO from [build/windows-versioninfo.json](../build/windows-versioninfo.json). To use a different file, pass `-VersionInfoFile <path>` to `build.ps1` or `WINDOWS_VERSIONINFO=<path>` to `make`.

| Field                 | Purpose                            | Default when blank            |
| --------------------- | ---------------------------------- | ----------------------------- |
| `fileVersion`         | Display version for `nssmr.exe`    | Build version                 |
| `productVersion`      | Display version for the product    | Build version                 |
| `fixedFileVersion`    | Numeric version for the executable | Derived from `fileVersion`    |
| `fixedProductVersion` | Numeric version for the product    | Derived from `productVersion` |

Fixed versions use up to four 16-bit numeric components. For example, both `v1.2.3` and `1.2.3-rc.1` derive `1.2.3.0`. A label without a numeric version prefix, such as `dev`, derives `0.0.0.0` and produces a build warning. To set a numeric version for a local build, supply a version such as `v1.2.3` with `-Version` in PowerShell or `VERSION` in `make`, or set the fixed fields directly.

## Releases

After CI passes on `main`, semantic-release uses Conventional Commits to determine whether to publish a new version. A release updates the [changelog](../CHANGELOG.md), creates a `vX.Y.Z` tag, and publishes a GitHub release.

The release workflow runs `make release-artifacts VERSION=vX.Y.Z` to build the Windows archives and `SHA256SUMS.txt` in `dist/`. Each archive contains `nssmr.exe`, the README and its logo, the license, and the changelog. The checksums cover the ZIP files.

---

<p align="center">
  <a href="gui-parity.md">← GUI Feature Parity</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="architecture.md">Architecture →</a>
</p>
