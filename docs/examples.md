<p align="center">
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="command-reference.md">Command Reference →</a>
</p>

---

# Examples

Run these commands in PowerShell as Administrator with `nssmr.exe` installed in a permanent directory on your `PATH`. If the executable is in your current directory, use `.\nssmr` in place of `nssmr`. Substitute your service names and paths in the deployment examples. To try logging and rotation with a program that comes with Windows, see [Test rotation with Windows ping](#test-rotation-with-windows-ping).

## Table of contents

- [Run a Python queue worker](#run-a-python-queue-worker)
  - [Set environment variables for the worker](#set-environment-variables-for-the-worker)
- [Capture standard output and error](#capture-standard-output-and-error)
  - [Combine both streams in one file](#combine-both-streams-in-one-file)
- [Rotate service logs](#rotate-service-logs)
  - [Rotate at child startup](#rotate-at-child-startup)
  - [Roll over by size while the service runs](#roll-over-by-size-while-the-service-runs)
  - [Rotate on demand](#rotate-on-demand)
- [Test rotation with Windows ping](#test-rotation-with-windows-ping)
- [Start a worker after a local database service](#start-a-worker-after-a-local-database-service)
- [Retry transient failures](#retry-transient-failures)
- [Check required files before launch](#check-required-files-before-launch)
- [Inspect and export a service](#inspect-and-export-a-service)

## Run a Python queue worker

This example assumes you have deployed a long-running `worker.py` and its virtual environment under `C:\Apps\Order Processing`. Set `AppDirectory` so the worker can resolve relative paths to its files. Python's `-u` option makes console output available for logging as the worker writes it. Use PowerShell 7.3 or later with default native argument passing to preserve the quotes around the script path. See [arguments and quoting](command-reference.md#arguments-and-quoting).

```powershell
nssmr install OrdersWorker 'C:\Apps\Order Processing\.venv\Scripts\python.exe' '-u "C:\Apps\Order Processing\worker.py"'
nssmr set OrdersWorker AppDirectory 'C:\Apps\Order Processing'
nssmr set OrdersWorker DisplayName 'Orders Queue Worker'
nssmr start OrdersWorker
nssmr status OrdersWorker
```

### Set environment variables for the worker

If the worker reads `APP_ENV` and `LOG_LEVEL`, use `AppEnvironmentExtra` to add them to the environment it receives. Each `KEY=VALUE` pair is a separate argument. `set` replaces the saved list, so include every entry you want the worker to receive from this setting. Restart the service after changing application settings.

```powershell
nssmr set OrdersWorker AppEnvironmentExtra 'APP_ENV=production' 'LOG_LEVEL=info'
nssmr get OrdersWorker AppEnvironmentExtra
nssmr restart OrdersWorker
```

## Capture standard output and error

Keep regular output and errors in separate files under ProgramData. NSSM Redux creates missing log directories when the service account has permission to create them. The account needs permission to append to the files and rename them during rotation.

```powershell
$logDir = "$env:ProgramData\OrdersWorker\Logs"
nssmr set OrdersWorker AppStdout "$logDir\worker-out.log"
nssmr set OrdersWorker AppStderr "$logDir\worker-err.log"
nssmr set OrdersWorker AppTimestampLog 1
nssmr restart OrdersWorker
```

Once the worker has written some output, use `Get-Content -LiteralPath "$logDir\worker-out.log" -Tail 20` to check the most recent lines. `AppTimestampLog` adds a timestamp to the start of each line.

### Combine both streams in one file

Point both settings to the same path. `logs\worker.log` is resolved relative to `AppDirectory`, so this example writes to `C:\Apps\Order Processing\logs\worker.log`.

```powershell
nssmr set OrdersWorker AppStdout 'logs\worker.log'
nssmr set OrdersWorker AppStderr 'logs\worker.log'
nssmr restart OrdersWorker
```

## Rotate service logs

Configure at least one output path before enabling rotation. Rotation renames the existing file with a UTC timestamp and reopens the original path for new output. Manage retention for the timestamped archives separately.

### Rotate at child startup

Archive an existing log when the worker launches if the file is at least 10 MiB and was last written at least an hour ago. This check runs at each child launch, including automatic restarts. Set the age threshold and both byte settings to `0` to archive any existing log at each launch.

```powershell
nssmr set OrdersWorker AppRotateFiles 1
nssmr set OrdersWorker AppRotateOnline 0
nssmr set OrdersWorker AppRotateSeconds 1h
nssmr set OrdersWorker AppRotateBytes 10485760
nssmr reset OrdersWorker AppRotateBytesHigh
nssmr restart OrdersWorker
```

### Roll over by size while the service runs

For a busy worker, roll over each log as its size reaches 25 MiB. The threshold is checked after writes, so an archive can be slightly larger than 25 MiB. `AppRotateSeconds` is a startup check. Setting it to `0` here makes size the only startup threshold as well.

```powershell
nssmr set OrdersWorker AppRotateFiles 1
nssmr set OrdersWorker AppRotateOnline 1
nssmr set OrdersWorker AppRotateSeconds 0
nssmr set OrdersWorker AppRotateBytes 26214400
nssmr reset OrdersWorker AppRotateBytesHigh
nssmr restart OrdersWorker
```

For a threshold of 5 GiB, set `AppRotateBytesHigh` to `1` and `AppRotateBytes` to `1073741824`, then restart the service. Use `AppRotateDelay`, for example `500ms`, to add a pause between renaming a log and reopening its path. See [logging and I/O settings](settings-reference.md#logging-and-io).

### Rotate on demand

With online rotation enabled, request a rollover before collecting logs for an incident. The command returns when Windows accepts the request. An idle stream may rotate only after it writes again.

```powershell
nssmr rotate OrdersWorker
```

## Test rotation with Windows ping

Run `ping.exe` against the local computer as a temporary service and capture its output. The demo uses manual service startup and enables online log rotation.

<details>
<summary>Run and remove the demo service</summary>

```powershell
$demoLogDir = "$env:ProgramData\NssmrLogDemo\Logs"
nssmr install NssmrLogDemo "$env:SystemRoot\System32\ping.exe" /t 127.0.0.1
nssmr set NssmrLogDemo Start manual
nssmr set NssmrLogDemo AppStdout "$demoLogDir\ping.log"
nssmr set NssmrLogDemo AppRotateFiles 1
nssmr set NssmrLogDemo AppRotateOnline 1
nssmr start NssmrLogDemo
```

Wait for a few ping replies, then request rotation.

```powershell
nssmr rotate NssmrLogDemo
```

As ping continues writing, look for a timestamped archive such as `ping-20260115T120000.000.log` alongside the active `ping.log`.

```powershell
Get-ChildItem -LiteralPath $demoLogDir -Filter 'ping*.log'
```

Stop and remove the demo service when finished.

```powershell
nssmr stop NssmrLogDemo
nssmr remove NssmrLogDemo
```

</details>

## Start a worker after a local database service

If the worker and its database run on the same Windows host, register the database as a service dependency. This example assumes SQL Server is registered as `MSSQLSERVER` and sets the worker to start automatically with a delay at boot. `DependOnService` takes Windows service names and replaces the saved dependency list.

```powershell
nssmr set OrdersWorker DependOnService MSSQLSERVER
nssmr set OrdersWorker Start delayed
nssmr get OrdersWorker DependOnService
```

## Retry transient failures

Give a worker at least 10 seconds between automatic restarts so it can wait out a temporary queue outage. Repeated runs shorter than 5 seconds trigger increasing backoff. If the worker uses exit code `2` to signal invalid configuration, use an override to stop the service on that code.

```powershell
nssmr set OrdersWorker AppExit Default Restart
nssmr set OrdersWorker AppRestartDelay 10s
nssmr set OrdersWorker AppThrottle 5s
nssmr set OrdersWorker AppExit 2 Exit
nssmr restart OrdersWorker
```

## Check required files before launch

A `Start/Pre` hook runs each time the wrapper is about to launch the worker. Exit code `99` aborts the launch.

<details>
<summary>Create and register the configuration check</summary>

If the worker needs `config\worker.yml`, save this as `check-config.cmd` in `AppDirectory`.

```text
@echo off
if not exist "config\worker.yml" exit /b 99
exit /b 0
```

Register the hook and restart the service to load it.

```powershell
nssmr set OrdersWorker AppEvents Start/Pre '.\check-config.cmd'
nssmr restart OrdersWorker
```

</details>

## Inspect and export a service

When the worker fails to start or stops writing to its log, check the service state, process tree, saved log path, and recent wrapper events.

```powershell
nssmr status OrdersWorker
nssmr processes OrdersWorker
nssmr get OrdersWorker AppStdout
Get-WinEvent -FilterHashtable @{
    LogName = 'Application'
    ProviderName = 'nssmr'
} -MaxEvents 10
```

Save the configured settings before moving the service to another host.

```powershell
nssmr dump OrdersWorker > .\OrdersWorker.txt
```

Review the exported commands for host-specific paths, account settings, and shell quoting. Redact any credentials before sharing an export. See [export a service configuration](command-reference.md#export-a-service-configuration).

---

<p align="center">
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="command-reference.md">Command Reference →</a>
</p>
