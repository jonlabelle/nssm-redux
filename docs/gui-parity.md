<p align="center">
  <a href="compatibility.md">← Compatibility</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="build.md">Build and Release →</a>
</p>

---

# GUI Feature Parity Checklist

This checklist maps settings from the classic NSSM GUI to their `nssmr` equivalents. For accepted values and examples, see the [settings reference](settings-reference.md).

## Managed service features

| Legacy GUI area                                                     | Status in `nssmr` | Notes                                                                                                                                         |
| ------------------------------------------------------------------- | ----------------- | --------------------------------------------------------------------------------------------------------------------------------------------- |
| Application path, arguments, and startup directory                  | Covered           | Use `install`, `Application`, `AppParameters`, and `AppDirectory`.                                                                            |
| Display name, description, and startup type                         | Covered           | Use `DisplayName`, `Description`, and `Start`.                                                                                                |
| Service account selection                                           | Covered           | `ObjectName` supports `LocalSystem`, built-in service accounts, virtual accounts, and custom credentials.                                     |
| Priority, affinity, and console visibility                          | Covered           | Use `AppPriority`, `AppAffinity`, and `AppNoConsole`.                                                                                         |
| Stop sequence and grace periods                                     | Covered           | Use `AppStopMethodSkip`, `AppStopMethodConsole`, `AppStopMethodWindow`, and `AppStopMethodThreads`.                                           |
| Restart policy and throttle delay                                   | Covered           | Use `AppExit`, `AppRestartDelay`, and `AppThrottle`. `AppExit` is richer than the GUI because it supports per-exit-code overrides.            |
| Redirected stdin/stdout/stderr                                      | Covered           | Use `AppStdin`, `AppStdout`, and `AppStderr`.                                                                                                 |
| Log rotation, age and size thresholds, rotate delay, and timestamps | Covered           | Use `AppRotateFiles`, `AppRotateOnline`, `AppRotateSeconds`, `AppRotateBytes`, `AppRotateBytesHigh`, `AppRotateDelay`, and `AppTimestampLog`. |
| Environment replacement and environment overlay                     | Covered           | Use `AppEnvironment` and `AppEnvironmentExtra`.                                                                                               |
| Lifecycle hooks                                                     | Covered           | Use `AppEvents` with classic keys such as `Start/Pre` and `Rotate/Post`.                                                                      |
| Service dependencies                                                | Covered in part   | `DependOnService` is supported.                                                                                                               |

## Current functional gaps

| Legacy GUI feature                                          | Status in `nssmr` | Notes                                                                                                                                                                                                                  |
| ----------------------------------------------------------- | ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Interactive desktop service (`SERVICE_INTERACTIVE_PROCESS`) | Missing           | Classic NSSM could enable desktop interaction for `LocalSystem` services from the Logon tab. `nssmr` does not currently expose a `Type` setting or an equivalent flag.                                                 |
| Redirect hook output through the service log streams        | Missing           | The GUI exposed a "Redirect output from hooks" option. `nssmr` runs hooks via `cmd.exe`, but does not currently wire hook stdout/stderr to `AppStdout` or `AppStderr`.                                                 |
| Truncate or replace redirected stdout/stderr files on open  | Missing           | Classic NSSM's Rotation tab could switch stdout/stderr to `CREATE_ALWAYS`. `nssmr` currently uses append-oriented file opening for redirected output.                                                                  |
| Dependency groups (`DependOnGroup`)                         | Missing           | Classic NSSM supported both `DependOnService` and `DependOnGroup`. `nssmr` currently exposes only `DependOnService`.                                                                                                   |
| Editing native Windows services                             | Limited           | Most settings require a `Parameters\Application` registry value. `ObjectName` and [service controls](command-reference.md#create-and-control-services) act directly through the Windows Service Control Manager (SCM). |

---

<p align="center">
  <a href="compatibility.md">← Compatibility</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="build.md">Build and Release →</a>
</p>
