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
| Redirect hook output through the service log streams                | Covered           | Set `AppRedirectHook` to `1` to send hook stdout and stderr to `AppStdout` and `AppStderr`.                                                   |
| Service and load-order group dependencies                           | Covered           | Use `DependOnService` for services and `DependOnGroup` for groups. Each setting has its own list.                                             |

## Current functional gaps

| Legacy GUI feature                                          | Status in `nssmr` | Notes                                                                                                                                                                                                           |
| ----------------------------------------------------------- | ----------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Interactive desktop service (`SERVICE_INTERACTIVE_PROCESS`) | Unsupported       | Windows runs services in Session 0, separate from the signed-in user's desktop. [Microsoft's interactive services documentation](https://learn.microsoft.com/en-us/windows/win32/services/interactive-services) |
| Truncate or replace redirected stdout/stderr files on open  | Unsupported       | Redirected output opens in append mode. `AppRotateFiles` can archive existing logs at startup.                                                                                                                  |
| Editing native Windows services                             | Limited           | `ObjectName` and [service controls](command-reference.md#create-and-control-services) use the Windows Service Control Manager (SCM) directly. Other settings require a `Parameters\Application` registry value. |

---

<p align="center">
  <a href="compatibility.md">← Compatibility</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="build.md">Build and Release →</a>
</p>
