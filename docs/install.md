# Installing, updating and removing

The program is one file. It needs no installer, no other program and no rights of an administrator.

Status: early development without an independent security review. Do not use it for real financial data. The commands on this page were tried on computers of GitHub with Linux, macOS 26, Windows Server 2025 and Windows 11. The warnings of macOS and Windows do not appear there; they are described as Apple and Microsoft do. Releases appear on the page [Releases](https://github.com/pblumer/moolah/releases); as long as there is none, [build it yourself](development.md).

## Which file

| Computer | File | Needs at least |
| --- | --- | --- |
| Linux, Intel or AMD | `moolah-linux-amd64` | Kernel 3.2 |
| Linux, ARM (such as a Raspberry Pi with a 64-bit system) | `moolah-linux-arm64` | Kernel 3.2 |
| macOS, Apple chip (M1 or later) | `moolah-darwin-arm64` | macOS 13 |
| macOS, Intel | `moolah-darwin-amd64` | macOS 13 |
| Windows, Intel or AMD | `moolah-windows-amd64.exe` | Windows 10 |
| Windows, ARM | `moolah-windows-arm64.exe` | Windows 10 |

The oldest systems are those that the Go compiler names; nobody tried them. The text of each release says on which systems this version was launched. Download the file for your computer and `SHA256SUMS` into the same folder.

## Check the file

The files are not signed with a certificate of Apple or Microsoft. Instead, GitHub confirms from which source and by which workflow each file was built. Check this before you start the program for the first time, and after each download of a new version.

**With a GitHub account:** install the [command line program of GitHub](https://cli.github.com), sign in with `gh auth login`, and run, with the name of your file:

```sh
gh attestation verify moolah-linux-amd64 --repo pblumer/moolah --signer-workflow pblumer/moolah/.github/workflows/release.yml
```

It has to end with "Verification succeeded!". If the file was changed or comes from somewhere else, it says "no attestations found" or "verifying with ... failed". Then do not start it.

**Without an account:** calculate the checksum of your file.

| System | Command, in the folder with both files |
| --- | --- |
| Linux | `sha256sum --check --ignore-missing SHA256SUMS` |
| macOS | `shasum -a 256 --check --ignore-missing SHA256SUMS` |
| Windows (PowerShell) | `Select-String -Path SHA256SUMS -Pattern (Get-FileHash moolah-windows-amd64.exe).Hash` |

On Linux and macOS it has to print the name of your file and `OK`. On Windows it has to print the line with the name of your file; if it prints nothing, the file is not the right one.

This finds a damaged download. But whoever could replace the file on the page could also replace `SHA256SUMS`. So also open the link "GitHub confirms this" in the text of the release, and compare the checksum of your file with the one there.

## Linux

```sh
mkdir -p ~/bin
mv moolah-linux-amd64 ~/bin/moolah
chmod +x ~/bin/moolah
~/bin/moolah
```

## macOS

```sh
mkdir -p ~/bin
mv moolah-darwin-arm64 ~/bin/moolah
chmod +x ~/bin/moolah
xattr -d com.apple.quarantine ~/bin/moolah
~/bin/moolah
```

A browser marks what it downloads. macOS refuses to start a marked program that Apple has not checked, and offers to move it to the trash. The fourth command removes the mark from this one file, so do it only after checking the file. "No such xattr" means that there was no mark.

Without this command: try to start the program once, then open System Settings, "Privacy & Security", scroll down to "Security", and choose "Open Anyway". Apple offers this for about an hour after the attempt and asks for your password. Never switch off the protection for the whole computer.

## Windows

In PowerShell, in the folder with the download:

```powershell
$folder = "$env:LOCALAPPDATA\Programs\Moolah"
New-Item -ItemType Directory -Force $folder
Move-Item moolah-windows-amd64.exe "$folder\moolah.exe"
Unblock-File "$folder\moolah.exe"
& "$folder\moolah.exe"
```

A browser marks what it downloads. If you open a marked program with a double click, Windows can warn about it, because it does not know the publisher. `Unblock-File` removes the mark from this one file, so do it only after checking the file.

**Smart App Control** of Windows 11, where it is switched on, blocks every unknown program without a signature, and has no exception for a single one. Whether to switch it off for the whole computer is your decision; Windows may not let you switch it on again without a new installation. We do not recommend it for this program.

## The first start

The program shows an address with a link for the setup. Open it on the same computer. The assistant asks for a passphrase, and shows a recovery key: write it down, because without both nobody can open the data again.

The window has to stay open while you use the program; `Ctrl+C` ends it. To let the system start it, see [Starting with the computer](autostart.md). For a phone, see [Access from other devices](remote-access.md). Then choose a folder for [regular backups](backups.md).

The data is not next to the program:

| System | Folder |
| --- | --- |
| Linux | `~/.local/share/moolah`, or `$XDG_DATA_HOME/moolah` |
| macOS | `~/Library/Application Support/Moolah` |
| Windows | `%LOCALAPPDATA%\Moolah` |

## Updating

The program never looks for a new version by itself and connects to no server for it. Look at the page Releases from time to time.

1. Download the new file and check it as above.
2. End the program: `Ctrl+C`, or as described in [Starting with the computer](autostart.md).
3. Make a [backup](backups.md#by-hand).
4. Keep the old file as `moolah-old`, and put the new one in its place, with the same commands as for installing.
5. Start it and enter the passphrase. If the new version stores data in another way, it first writes a backup to `backups` in the data folder, and then changes the data.

`moolah version` shows which version you have.

## Going back

End the program, and put the old file back in its place. If it starts, that was all.

If it says "the data was written by a newer version of this program", the update has changed how the data is stored. Then the old version needs the data from before the update. **What you entered since then is not in it.** Restore the newest backup from `backups` in the data folder to a new folder, with the old version:

```sh
moolah restore --input ~/.local/share/moolah/backups/before-migration-DATE.backup --data-dir ~/moolah-before
moolah serve --data-dir ~/moolah-before
```

Your data of the new version stays where it is, so you can still change your mind. The restored copy makes no regular backups until the administrator chooses a folder.

## Removing

1. If you want to keep the data, make a [backup](backups.md#by-hand) and restore it once to see that it works. You need the program, the passphrase or the recovery key to open it later.
2. End the program, and undo what you set up: [starting with the computer](autostart.md), the passing on of Tailscale or Caddy, the icon on the home screen of a phone, and the entry in the settings of an agent.
3. Delete the program file, `~/bin/moolah` or the folder `%LOCALAPPDATA%\Programs\Moolah`.
4. Delete the data folder from the table above. **Without a backup, this data is gone for good.** Backups in other folders stay until you delete them.

The program changes nothing else on the computer: no entries in the registry of Windows, no services, no settings of the system.

## Building the same file yourself

You do not have to trust the computers of GitHub. On Linux with Go, Node.js and make, the same commit gives the same files:

```sh
git clone https://github.com/pblumer/moolah && cd moolah
git checkout VERSION
make release VERSION=VERSION
```

Compare `bin/release/SHA256SUMS` with the file of the release. `moolah-components.cdx.json` lists everything that the program contains, with versions and licenses, in the format CycloneDX 1.6; `moolah licenses` shows the texts of the licenses.
