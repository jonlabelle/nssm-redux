<p align="center">
  <a href="build.md">← Build and Release</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
</p>

---

# Architecture

- `internal/config` defines the portable service model, supported settings, and configuration export.
- `internal/scm` integrates with the Windows Service Control Manager (SCM) and registry.
- `internal/runtime` handles child process startup, output logging and rotation, and restart policy.
- `internal/svcwrap` runs the Windows service, supervises the managed process, and runs `AppEvents` hooks.
- `internal/support` provides portable helpers for command-line quoting and environment merging.

## Runtime model

1. The installed Windows service launches `nssmr service <name>`.
2. `internal/svcwrap` loads the service definition from SCM and the `Parameters` registry key. It reuses that configuration for automatic child restarts.
3. `internal/runtime` starts the managed executable with the requested environment, working directory, stdio redirection, and optional timestamp/rotation logging.
4. `internal/svcwrap` runs `AppEvents` hooks around start, stop, exit, power, and rotate transitions.
5. When the child exits, the supervisor applies `AppExit`, `AppRestartDelay`, and `AppThrottle` to decide whether and when to restart it.

The service model, argument quoting, and environment merging are portable so their tests can run on Linux and macOS.

---

<p align="center">
  <a href="build.md">← Build and Release</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
</p>
