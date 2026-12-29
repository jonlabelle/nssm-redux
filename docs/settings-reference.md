<p align="center">
  <a href="command-reference.md">← Command Reference</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="compatibility.md">Compatibility →</a>
</p>

---

# Settings Reference

Use these settings with `nssmr get`, `nssmr set`, and `nssmr reset`. See the [command reference](command-reference.md#read-and-change-settings) for syntax.

Restart the Windows service with `nssmr restart <service>` to load changes to application settings such as arguments, environment, hooks, and logging.

## Value conventions

| Kind                 | Accepted input                                                           | Used by                                                                                                                   | Example                                              |
| -------------------- | ------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Boolean              | `1`, `0`, `true`, `false`, `yes`, `no`, `on`, `off`                      | `AppRotateFiles`, `AppRotateOnline`, `AppTimestampLog`, `AppRedirectHook`, `AppNoConsole`, `AppKillProcessTree`           | `nssmr set MyService AppRotateOnline 1`              |
| Millisecond duration | Integer milliseconds or Go duration strings like `1500ms`, `2s`, `1m30s` | `AppRestartDelay`, `AppThrottle`, `AppStopMethodConsole`, `AppStopMethodWindow`, `AppStopMethodThreads`, `AppRotateDelay` | `nssmr set MyService AppThrottle 2s`                 |
| Rotation age         | Integer seconds or Go duration strings                                   | `AppRotateSeconds`                                                                                                        | `nssmr set MyService AppRotateSeconds 1h`            |
| Multi-value list     | Each CLI argument becomes one stored entry                               | `AppEnvironment`, `AppEnvironmentExtra`, `DependOnService`, `DependOnGroup`                                               | `nssmr set MyService DependOnService Tcpip Dnscache` |
| Additional key       | Required selector between `<setting>` and the value                      | `AppExit`, `AppEvents`                                                                                                    | `nssmr set MyService AppExit Default Restart`        |

## Application and environment

| Setting               | Value format                    | What it controls                                                                                              | Reset/default                                      | Example                                                                             |
| --------------------- | ------------------------------- | ------------------------------------------------------------------------------------------------------------- | -------------------------------------------------- | ----------------------------------------------------------------------------------- |
| `Application`         | Executable path                 | Managed program to launch                                                                                     | Required. Use `set` to change the executable path. | `nssmr set MyService Application "C:\apps\worker.exe"`                              |
| `AppParameters`       | Raw argument string             | Arguments passed to the application. See [arguments and quoting](command-reference.md#arguments-and-quoting). | Reset clears the stored arguments.                 | `nssmr set MyService AppParameters '--config "C:\Program Files\Worker\worker.yml"'` |
| `AppDirectory`        | Directory path                  | Working directory for the child process. Relative log paths resolve from here.                                | Reset falls back to the executable directory.      | `nssmr set MyService AppDirectory "C:\apps"`                                        |
| `AppEnvironment`      | One or more `KEY=VALUE` entries | Replaces the inherited environment when set                                                                   | Reset returns to the service process environment.  | `nssmr set MyService AppEnvironment "ENV=prod" "PORT=8080"`                         |
| `AppEnvironmentExtra` | One or more `KEY=VALUE` entries | Merges on top of the inherited environment or `AppEnvironment`. Keys are case-insensitive.                    | Reset removes the overlay.                         | `nssmr set MyService AppEnvironmentExtra "PATH=C:\tools" "LOG_LEVEL=debug"`         |

## Restart and process policy

| Setting              | Value format                                                                                                                                                   | What it controls                                                                                                           | Reset/default                                                                           | Example                                                       |
| -------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------- | ------------------------------------------------------------- |
| `AppExit`            | Additional key `Default`, `*`, or an exit code plus action `Restart`, `Ignore`, or `Exit`                                                                      | Restart policy by exit code. `Suicide` is accepted as an alias for `Exit`.                                                 | Reset `Default` returns to `Restart`. Reset a specific code removes only that override. | `nssmr set MyService AppExit 2 Ignore`                        |
| `AppRestartDelay`    | Milliseconds or duration                                                                                                                                       | Minimum wait before an automatic child restart.                                                                            | Default is `0`.                                                                         | `nssmr set MyService AppRestartDelay 5s`                      |
| `AppThrottle`        | Milliseconds or duration                                                                                                                                       | Exits sooner than this threshold trigger exponential restart backoff. The service reports `SERVICE_PAUSED` during backoff. | Default is `1500` ms.                                                                   | `nssmr set MyService AppThrottle 2s`                          |
| `AppPriority`        | `REALTIME_PRIORITY_CLASS`, `HIGH_PRIORITY_CLASS`, `ABOVE_NORMAL_PRIORITY_CLASS`, `NORMAL_PRIORITY_CLASS`, `BELOW_NORMAL_PRIORITY_CLASS`, `IDLE_PRIORITY_CLASS` | Win32 priority class for the managed process. Short aliases like `high` also work.                                         | Default is `NORMAL_PRIORITY_CLASS`.                                                     | `nssmr set MyService AppPriority ABOVE_NORMAL_PRIORITY_CLASS` |
| `AppAffinity`        | CPU list such as `0-3,6`                                                                                                                                       | Restricts the managed process to selected CPUs                                                                             | Reset returns to all available CPUs.                                                    | `nssmr set MyService AppAffinity 0-3`                         |
| `AppNoConsole`       | Boolean                                                                                                                                                        | Launches the process without creating a new console window                                                                 | Default is `0`.                                                                         | `nssmr set MyService AppNoConsole 1`                          |
| `AppKillProcessTree` | Boolean                                                                                                                                                        | Uses a Windows Job Object to terminate descendants when the app exits or forced stop is reached                            | Default is `1`.                                                                         | `nssmr set MyService AppKillProcessTree 0`                    |

`Restart` relaunches the child after any configured delay or backoff. `Ignore` leaves the wrapper running after the child exits. `Exit` stops the service and reports the child exit code. During throttle backoff, `nssmr continue` skips the remaining wait.

## Stop behavior

| Setting                | Value format             | What it controls                                                                        | Reset/default         | Example                                       |
| ---------------------- | ------------------------ | --------------------------------------------------------------------------------------- | --------------------- | --------------------------------------------- |
| `AppStopMethodSkip`    | Numeric bitmask          | Disables stop phases from the default console -> window -> thread -> terminate sequence | Default is `0`.       | `nssmr set MyService AppStopMethodSkip 8`     |
| `AppStopMethodConsole` | Milliseconds or duration | Wait after sending `CTRL_C_EVENT`                                                       | Default is `1500` ms. | `nssmr set MyService AppStopMethodConsole 3s` |
| `AppStopMethodWindow`  | Milliseconds or duration | Wait after posting window close messages                                                | Default is `1500` ms. | `nssmr set MyService AppStopMethodWindow 3s`  |
| `AppStopMethodThreads` | Milliseconds or duration | Wait after posting `WM_QUIT` to process threads                                         | Default is `1500` ms. | `nssmr set MyService AppStopMethodThreads 3s` |

### `AppStopMethodSkip` bits

| Bit value | Skips this phase                 |
| --------- | -------------------------------- |
| `1`       | Console control (`CTRL_C_EVENT`) |
| `2`       | Window close messages            |
| `4`       | Thread `WM_QUIT`                 |
| `8`       | Forced termination               |

With bit `8` set, a managed process that survives the graceful stop phases can keep running after the service stops.

## Hooks

Use `nssmr set <service> AppEvents <hook> <command>` to configure a lifecycle hook. Use `nssmr reset <service> AppEvents <hook>` to remove it.

Use `nssmr set MyService AppRedirectHook 1` to send hook stdout to `AppStdout` and hook stderr to `AppStderr`. Hook output shares the managed process's log files, timestamps, and rotation settings. The default is `0`.

### Supported hook keys

| Hook key       | When it runs                                                                      | Example                                                                  |
| -------------- | --------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| `Start/Pre`    | Before launching the managed process. Exit code `99` aborts the start or restart. | `nssmr set MyService AppEvents Start/Pre "C:\hooks\before-start.cmd"`    |
| `Start/Post`   | After the service reaches the running state                                       | `nssmr set MyService AppEvents Start/Post "C:\hooks\after-start.cmd"`    |
| `Stop/Pre`     | Before the stop sequence begins                                                   | `nssmr set MyService AppEvents Stop/Pre "C:\hooks\before-stop.cmd"`      |
| `Exit/Post`    | When the wrapper handles a child exit through the `AppExit` policy                | `nssmr set MyService AppEvents Exit/Post "C:\hooks\after-exit.cmd"`      |
| `Power/Change` | When Windows reports a power status change                                        | `nssmr set MyService AppEvents Power/Change "C:\hooks\power-change.cmd"` |
| `Power/Resume` | When Windows resumes from sleep                                                   | `nssmr set MyService AppEvents Power/Resume "C:\hooks\resume.cmd"`       |
| `Rotate/Pre`   | Before an online log rotation request is handled                                  | `nssmr set MyService AppEvents Rotate/Pre "C:\hooks\before-rotate.cmd"`  |
| `Rotate/Post`  | After an online log rotation request is handled                                   | `nssmr set MyService AppEvents Rotate/Post "C:\hooks\after-rotate.cmd"`  |

### Hook runtime notes

Hooks run through `cmd.exe /d /s /c` with a 30-second timeout and inherit the merged service environment. The wrapper waits for `Start/Pre`, `Stop/Pre`, and `Rotate/Pre` before continuing. Post and power hooks run asynchronously.

With `AppRedirectHook` enabled, the wrapper opens the logs before `Start/Pre` and lets outstanding redirected hooks finish before closing the logs on service exit or reopening them for a child restart. Once the restart delay ends, the wrapper coalesces new power events and runs each affected power hook once after the new child starts.

Timestamps and online rotation use pipes. After a command exits, the wrapper drains buffered output with a two-second idle timeout and a five-second total drain budget. An output warning leaves a hook's exit code intact. Plain append-only logs use file handles, which a detached child can keep writing to after the service stops.

If a log write stalls past the drain budget, the wrapper reports incomplete output and defers closing that file until Windows returns. If the previous operation is still pending when a restart needs that log, the wrapper reports a log error instead of launching a child without its configured output. This applies whether or not `AppRedirectHook` is enabled.

| Variable                     | Meaning                                                                                                                    |
| ---------------------------- | -------------------------------------------------------------------------------------------------------------------------- |
| `NSSM_SERVICE_NAME`          | Managed service name                                                                                                       |
| `NSSM_SERVICE_DISPLAYNAME`   | Service display name                                                                                                       |
| `NSSM_COMMAND_LINE`          | Managed application plus stored `AppParameters`                                                                            |
| `NSSM_APPLICATION_PID`       | Current child PID when a managed process is running                                                                        |
| `NSSM_EVENT`                 | Hook event name such as `Start`, `Stop`, or `Rotate`                                                                       |
| `NSSM_ACTION`                | Hook action such as `Pre`, `Post`, `Change`, or `Resume`                                                                   |
| `NSSM_TRIGGER`               | Reason the hook fired                                                                                                      |
| `NSSM_LAST_CONTROL`          | Most recent service control handled by the wrapper                                                                         |
| `NSSM_START_REQUESTED_COUNT` | Number of start attempts requested                                                                                         |
| `NSSM_START_COUNT`           | Number of successful child launches                                                                                        |
| `NSSM_THROTTLE_COUNT`        | Consecutive fast exits during restart backoff. Resets when a child launches successfully or `continue` clears the backoff. |
| `NSSM_EXIT_COUNT`            | Number of managed-process exits observed                                                                                   |
| `NSSM_EXITCODE`              | Last child exit code when an exit has been observed and the hook has no current child                                      |
| `NSSM_RUNTIME`               | Service wrapper runtime in milliseconds                                                                                    |
| `NSSM_APPLICATION_RUNTIME`   | Current or last managed-process runtime in milliseconds                                                                    |
| `NSSM_PID`                   | `nssmr service` process ID                                                                                                 |
| `NSSM_DEADLINE`              | Hook timeout in milliseconds                                                                                               |
| `NSSM_HOOK_VERSION`          | Hook interface version, set to `1`                                                                                         |
| `NSSM_EXE`                   | Path to the `nssmr` executable                                                                                             |
| `NSSM_CONFIGURATION`         | Empty                                                                                                                      |
| `NSSM_VERSION`               | `dev`, including in release builds                                                                                         |
| `NSSM_BUILD_DATE`            | Empty                                                                                                                      |

## Logging and I/O

For complete configurations, see the [log path and rotation examples](examples.md#capture-standard-output-and-error).

| Setting              | Value format              | What it controls                                                                            | Reset/default                                 | Example                                               |
| -------------------- | ------------------------- | ------------------------------------------------------------------------------------------- | --------------------------------------------- | ----------------------------------------------------- |
| `AppStdin`           | File path                 | File opened for standard input. Relative paths resolve from `AppDirectory`.                 | Reset unsets stdin redirection.               | `nssmr set MyService AppStdin "data\input.txt"`       |
| `AppStdout`          | File path                 | Redirect target for standard output. Parent directories are created automatically.          | Reset unsets stdout redirection.              | `nssmr set MyService AppStdout "logs\worker.out.log"` |
| `AppStderr`          | File path                 | Redirect target for standard error. If it matches `AppStdout`, both streams share one file. | Reset unsets stderr redirection.              | `nssmr set MyService AppStderr "logs\worker.err.log"` |
| `AppRotateFiles`     | Boolean                   | Enables rotation of existing logs when a child process starts and allows online rotation.   | Default is `0`.                               | `nssmr set MyService AppRotateFiles 1`                |
| `AppRotateOnline`    | Boolean                   | Enables manual rotation and size-triggered rollover while the service is running.           | Default is `0`.                               | `nssmr set MyService AppRotateOnline 1`               |
| `AppRotateSeconds`   | Seconds or duration       | Minimum time since the log was last modified for startup rotation. Stored in whole seconds. | Default is `0`, which disables the age check. | `nssmr set MyService AppRotateSeconds 3600`           |
| `AppRotateBytes`     | Unsigned 32-bit low half  | Low 32 bits of the size threshold used for startup rotation and online rollover             | Default is `0`.                               | `nssmr set MyService AppRotateBytes 1073741824`       |
| `AppRotateBytesHigh` | Unsigned 32-bit high half | High 32 bits of the size threshold. Use it for thresholds of 4 GiB or more.                 | Default is `0`.                               | `nssmr set MyService AppRotateBytesHigh 1`            |
| `AppRotateDelay`     | Milliseconds or duration  | Sleep after renaming a log before reopening it                                              | Default is `0`.                               | `nssmr set MyService AppRotateDelay 500ms`            |
| `AppTimestampLog`    | Boolean                   | Prefixes each log line with `YYYY-MM-DD HH:MM:SS.mmm:`                                      | Default is `0`.                               | `nssmr set MyService AppTimestampLog 1`               |

At child startup, an existing log must meet every configured age and size threshold to rotate. With both thresholds set to zero, any existing log is eligible. The total size threshold in bytes is `AppRotateBytesHigh << 32 | AppRotateBytes`.

Piped logs that belong only to the child rotate alongside launch. When hooks share the logs, the wrapper prepares them before `Start/Pre`. A Stop request during a restart cancels that preparation. The wrapper reopens the logs in append mode when needed to capture `Stop/Pre`. Pending hook writes and post-exit output draining can end a rotation delay early.

When a timestamped archive name is already in use, the new archive gets a numeric suffix before the file extension.

### Online rotation

Redirect `AppStdout` or `AppStderr` and set both `AppRotateFiles` and `AppRotateOnline` to `1`. Restart the service to load these settings. Run `nssmr rotate <service>` for manual rotation, or set a size threshold for automatic rollover while the child runs.

`rotate` returns once the Windows Service Control Manager (SCM) accepts the request. The wrapper coalesces repeat requests into at most one pending rotation. Check the `nssmr` event log entries for rotation errors.

## Service metadata and identity

| Setting           | Value format                                                                                   | What it controls                                                                                     | Reset/default                      | Example                                                      |
| ----------------- | ---------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------- | ---------------------------------- | ------------------------------------------------------------ |
| `DisplayName`     | String                                                                                         | SCM display name shown in Services                                                                   | Reset returns to the service name. | `nssmr set MyService DisplayName "My Worker Service"`        |
| `Description`     | String                                                                                         | SCM service description                                                                              | Reset clears the description.      | `nssmr set MyService Description "Background queue worker"`  |
| `Start`           | `SERVICE_AUTO_START`, `SERVICE_DELAYED_AUTO_START`, `SERVICE_DEMAND_START`, `SERVICE_DISABLED` | Service startup type. Short aliases like `automatic`, `delayed`, `manual`, and `disabled` also work. | Default is `SERVICE_AUTO_START`.   | `nssmr set MyService Start SERVICE_DELAYED_AUTO_START`       |
| `DependOnService` | One or more service names                                                                      | SCM service dependencies that must start first                                                       | Reset clears service dependencies. | `nssmr set MyService DependOnService Tcpip Dnscache`         |
| `DependOnGroup`   | One or more load-order group names                                                             | SCM load-order groups that must have a running member                                                | Reset clears group dependencies.   | `nssmr set MyService DependOnGroup "Example Group"`          |
| `ObjectName`      | Service account, plus a password for custom accounts                                           | SCM logon identity. Built-in accounts and `NT Service\<service>` need no password.                   | Reset returns to `LocalSystem`.    | `nssmr set MyService ObjectName "NT AUTHORITY\LocalService"` |

`DependOnService` and `DependOnGroup` manage their lists independently. A `DependOnService` command that includes an explicit `+GroupName` entry replaces both lists for compatibility with existing commands. `get` prints group names without the `+` prefix.

Concurrent edits to the same service use an empty `nssmr-dependencies.lock` file in the system Windows directory. The file is shared across sessions and access is restricted to administrators and SYSTEM.

For a custom account, supply the password as the final argument, as in `nssmr set MyService ObjectName 'ACME\svc-worker' '<password>'`. Windows can record command-line arguments in plain text when process command-line auditing is enabled. [Microsoft's process command-line auditing documentation](https://learn.microsoft.com/en-us/windows-server/identity/ad-ds/manage/component-updates/command-line-process-auditing)

---

<p align="center">
  <a href="command-reference.md">← Command Reference</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="compatibility.md">Compatibility →</a>
</p>
