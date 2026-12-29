<p align="center">
  <a href="settings-reference.md">← Settings Reference</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="gui-parity.md">GUI Feature Parity →</a>
</p>

---

# Compatibility

`nssmr` uses the classic NSSM registry layout for application settings under `HKLM\SYSTEM\CurrentControlSet\Services\<name>\Parameters`. The Windows Service Control Manager (SCM) stores the registered service executable, metadata, and identity. An existing service continues to run the executable registered with SCM when its application settings are edited.

- Check service management scripts against the [command reference](command-reference.md).
- Check stored configuration against the [settings reference](settings-reference.md).
- Match settings from the original GUI using the [GUI feature parity checklist](gui-parity.md).
- Review service recovery settings if you use `AppExit Suicide`. Classic NSSM uses that action to simulate a crash. In `nssmr`, `Suicide` is an alias for `Exit`, which stops the service and reports the child exit code.

---

<p align="center">
  <a href="settings-reference.md">← Settings Reference</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="README.md">Docs</a>
  &nbsp;&nbsp;&nbsp;&nbsp;
  <a href="gui-parity.md">GUI Feature Parity →</a>
</p>
