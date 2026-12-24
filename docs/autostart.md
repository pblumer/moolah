# Starting with the computer

The program is a single file, see [Installing](install.md). The system can start it for you. Replace the paths with yours.

**After every start the data is locked.** Open `http://127.0.0.1:7420` on the computer and enter the passphrase; until then other devices see that somebody has to do this.

For a computer without a screen, `--passphrase-file FILE` reads the passphrase from a file that only you can read. Whoever gets the disk then also has the passphrase, so the encryption no longer protects against theft of the computer. Prefer to enter it, or encrypt the whole disk.

Without a terminal, the link for the first setup is in the file `setup-link` in the data directory, for 30 minutes after the start.

Status: the Linux file was checked with `systemd-analyze` and the macOS file for its form. None of the three ways has been tried over a real restart yet.

## Linux (systemd)

`~/.config/systemd/user/moolah.service`:

```ini
[Unit]
Description=Moolah

[Service]
ExecStart=%h/bin/moolah serve
Restart=on-failure

[Install]
WantedBy=default.target
```

```
systemctl --user daemon-reload
systemctl --user enable --now moolah
```

It starts when you sign in to the computer. `loginctl enable-linger` lets it start before that. Messages: `journalctl --user -u moolah`. To end it: `systemctl --user disable --now moolah`.

## macOS (launchd)

`~/Library/LaunchAgents/moolah.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>moolah</string>
	<key>ProgramArguments</key>
	<array>
		<string>/Users/YOU/bin/moolah</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
```

```
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/moolah.plist
```

It starts when you sign in. To end it: `launchctl bootout gui/$(id -u)/moolah`.

## Windows (Task Scheduler)

In PowerShell:

```powershell
$action = New-ScheduledTaskAction -Execute "$env:LOCALAPPDATA\Programs\Moolah\moolah.exe" -Argument "serve"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME"
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName "Moolah" -Action $action -Trigger $trigger -Settings $settings
```

It starts when you sign in and shows a window with its messages; closing the window ends the program. Without `ExecutionTimeLimit` Windows would end it after three days. To remove it: `Unregister-ScheduledTask -TaskName "Moolah"`.

## Together with access from other devices

Add the options from [Access from other devices](remote-access.md) after `serve`, for example `--public-url https://laptop.tail1234.ts.net`. In the macOS file each option and each value is a `<string>` of its own.
