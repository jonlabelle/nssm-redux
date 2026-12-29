<p align="center">
  <a href="examples.md">← Examples</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="settings-reference.md">Settings Reference →</a>
</p>

---

# Command Reference

The examples assume `nssmr` is on your `PATH`. To run it from the current directory in PowerShell, use `.\nssmr`. The `<service>` argument is the Windows service name registered with the Windows Service Control Manager (SCM).

## Create and control services

| Command    | Syntax                                                 | What it does                                                                                                       | Example                                                       |
| ---------- | ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------- |
| `install`  | `nssmr install <service> <application> [arguments...]` | Creates a managed service and stores its arguments in `AppParameters`.                                             | `nssmr install MyService "C:\apps\worker.exe" --listen :8080` |
| `remove`   | `nssmr remove <service>`                               | Attempts to stop the service, marks it for deletion, and removes its `Parameters` registry tree if present.        | `nssmr remove MyService`                                      |
| `start`    | `nssmr start <service>`                                | Starts the service and waits up to 30 seconds for `SERVICE_RUNNING`.                                               | `nssmr start MyService`                                       |
| `stop`     | `nssmr stop <service>`                                 | Stops the service and waits up to 30 seconds for `SERVICE_STOPPED`.                                                | `nssmr stop MyService`                                        |
| `restart`  | `nssmr restart <service>`                              | Stops, then starts the service again.                                                                              | `nssmr restart MyService`                                     |
| `pause`    | `nssmr pause <service>`                                | Acknowledges a pause request during restart-throttle backoff.                                                      | `nssmr pause MyService`                                       |
| `continue` | `nssmr continue <service>`                             | Cancels the remaining throttle-backoff wait and retries immediately when the service is paused in restart backoff. | `nssmr continue MyService`                                    |
| `rotate`   | `nssmr rotate <service>`                               | Sends an [online log rotation request](settings-reference.md#online-rotation) to a running service.                | `nssmr rotate MyService`                                      |

Service controls act on the named Windows service, subject to SCM permissions. Confirm the service name before running `remove`, which can delete services created by other tools.

## Inspect services

| Command      | Syntax                                    | What it does                                                                                                    | Example                                    |
| ------------ | ----------------------------------------- | --------------------------------------------------------------------------------------------------------------- | ------------------------------------------ |
| `status`     | `nssmr status <service>`                  | Prints the symbolic SCM state name such as `SERVICE_RUNNING`.                                                   | `nssmr status MyService`                   |
| `statuscode` | `nssmr statuscode <service>`              | Prints the numeric Windows service state code.                                                                  | `nssmr statuscode MyService`               |
| `list`       | `nssmr list`                              | Lists services with a `Parameters\Application` registry value, including classic NSSM services with that value. | `nssmr list`                               |
| `processes`  | `nssmr processes <service> [service...]`  | Prints the process tree for each service, with process IDs and executable paths when available.                 | `nssmr processes ApiService WorkerService` |
| `dump`       | `nssmr dump <service> [new-service-name]` | Exports commands to recreate the supported service configuration.                                               | `nssmr dump MyService CloneService`        |

`SERVICE_RUNNING` describes the service wrapper. With `AppExit=Ignore`, the wrapper can stay running after the managed process exits.

### Export a service configuration

`dump` uses Windows native argument quoting. Review the commands and adapt the quoting to your shell before running them. Replace the `****` password placeholder for a custom service account. When cloning a service with a virtual account, change the account in the exported command to `NT Service\<new-service-name>`.

Arguments, environment variables, and hook commands can contain credentials. Share only redacted excerpts of the export.

## Read and change settings

| Command | Syntax                                                  | What it does                                                                          | Example                                      |
| ------- | ------------------------------------------------------- | ------------------------------------------------------------------------------------- | -------------------------------------------- |
| `get`   | `nssmr get <service> <setting> [additional]`            | Prints the saved value or its default. Multi-value settings print one line per entry. | `nssmr get MyService AppEnvironmentExtra`    |
| `set`   | `nssmr set <service> <setting> [additional] [value...]` | Replaces the current value for a setting.                                             | `nssmr set MyService AppDirectory "C:\apps"` |
| `reset` | `nssmr reset <service> <setting> [additional]`          | Clears the stored value or restores its default. `unset` is an alias.                 | `nssmr reset MyService AppThrottle`          |

Reading or changing settings such as `AppParameters` and `DisplayName` requires a `Parameters\Application` registry value, as does `dump`. `ObjectName` reads and changes the service account directly through SCM.

Restart the Windows service to apply changes to application settings. Automatic child restarts reuse the settings loaded at service startup.

## Utility and internal commands

| Command   | Syntax                    | What it does                                                          | Example                   |
| --------- | ------------------------- | --------------------------------------------------------------------- | ------------------------- |
| `help`    | `nssmr help`              | Prints usage, notes, and examples.                                    | `nssmr help`              |
| `version` | `nssmr version`           | Prints the CLI version string.                                        | `nssmr version`           |
| `service` | `nssmr service <service>` | Internal entry point that Windows calls to run the installed service. | `nssmr service MyService` |

## Parameter notes

For accepted values and selectors such as `Default` or `Start/Pre`, see the [settings reference](settings-reference.md).

### Arguments and quoting

Quote an executable path that contains spaces. `install` and `set AppParameters` join the arguments they receive with spaces. To preserve quotes that the child program needs, pass its argument string with those quotes embedded.

In PowerShell 7.3 or later with default native argument passing, wrap the argument string in single quotes so the inner double quotes are preserved.

```powershell
nssmr install MyService "C:\apps\worker.exe" '--config "C:\Program Files\Worker\worker.yml"'
nssmr set MyService AppParameters '--config "C:\Program Files\Worker\worker.yml"'
```

Use `nssmr get MyService AppParameters` to check the stored string.

---

<p align="center">
  <a href="examples.md">← Examples</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="settings-reference.md">Settings Reference →</a>
</p>
