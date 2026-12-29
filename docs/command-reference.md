<p align="center">
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="settings-reference.md">Settings Reference →</a>
</p>

---

# Command Reference

The examples use `nssmr` on your `PATH`. To run it from the current directory in PowerShell, use `.\nssmr.exe`.

## Create And Control Services

| Command    | Syntax                                                 | What it does                                                                                                       | Example                                                       |
| ---------- | ------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------- |
| `install`  | `nssmr install <service> <application> [arguments...]` | Creates a managed service. Everything after `<application>` becomes the initial `AppParameters` string.            | `nssmr install MyService "C:\apps\worker.exe" --listen :8080` |
| `remove`   | `nssmr remove <service>`                               | Deletes the service and its `Parameters` registry tree.                                                            | `nssmr remove MyService`                                      |
| `start`    | `nssmr start <service>`                                | Starts the service if it is not already running.                                                                   | `nssmr start MyService`                                       |
| `stop`     | `nssmr stop <service>`                                 | Stops the service and waits for it to reach `SERVICE_STOPPED`.                                                     | `nssmr stop MyService`                                        |
| `restart`  | `nssmr restart <service>`                              | Stops, then starts the service again.                                                                              | `nssmr restart MyService`                                     |
| `pause`    | `nssmr pause <service>`                                | Acknowledges a pause request during restart-throttle backoff.                                                      | `nssmr pause MyService`                                       |
| `continue` | `nssmr continue <service>`                             | Cancels the remaining throttle-backoff wait and retries immediately when the service is paused in restart backoff. | `nssmr continue MyService`                                    |
| `rotate`   | `nssmr rotate <service>`                               | Requests online log rotation for a running service. Requires `AppRotateFiles=1` and `AppRotateOnline=1`.           | `nssmr rotate MyService`                                      |

## Inspect Services

| Command      | Syntax                                    | What it does                                                                                       | Example                                    |
| ------------ | ----------------------------------------- | -------------------------------------------------------------------------------------------------- | ------------------------------------------ |
| `status`     | `nssmr status <service>`                  | Prints the symbolic SCM state name such as `SERVICE_RUNNING`.                                      | `nssmr status MyService`                   |
| `statuscode` | `nssmr statuscode <service>`              | Prints the numeric Windows service state code.                                                     | `nssmr statuscode MyService`               |
| `list`       | `nssmr list`                              | Lists services installed by `nssmr`.                                                               | `nssmr list`                               |
| `processes`  | `nssmr processes <service> [service...]`  | Prints the process tree for each named service, with process IDs and executable paths.             | `nssmr processes ApiService WorkerService` |
| `dump`       | `nssmr dump <service> [new-service-name]` | Emits commands to recreate the stored configuration, including the current `AppParameters` string. | `nssmr dump MyService CloneService`        |

## Read And Change Settings

| Command | Syntax                                                  | What it does                                                                | Example                                      |
| ------- | ------------------------------------------------------- | --------------------------------------------------------------------------- | -------------------------------------------- |
| `get`   | `nssmr get <service> <setting> [additional]`            | Prints the current value. Multi-value settings print one line per entry.    | `nssmr get MyService AppEnvironmentExtra`    |
| `set`   | `nssmr set <service> <setting> [additional] [value...]` | Replaces the current value for a setting.                                   | `nssmr set MyService AppDirectory "C:\apps"` |
| `reset` | `nssmr reset <service> <setting> [additional]`          | Removes the stored value or restores the built-in default for that setting. | `nssmr reset MyService AppThrottle`          |

## Utility And Internal Commands

| Command   | Syntax                    | What it does                                                          | Example                   |
| --------- | ------------------------- | --------------------------------------------------------------------- | ------------------------- |
| `version` | `nssmr version`           | Prints the CLI version string.                                        | `nssmr version`           |
| `service` | `nssmr service <service>` | Internal entry point that Windows calls to run the installed service. | `nssmr service MyService` |

## Parameter Notes

- `<service>` is the Windows service name. Use the same name you passed to `install`.
- Quote paths with spaces and any argument that your shell would otherwise split.
- For accepted values and selectors such as `Default` or `Start/Pre`, see the [settings reference](settings-reference.md).

---

<p align="center">
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="settings-reference.md">Settings Reference →</a>
</p>
