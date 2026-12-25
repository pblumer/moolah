# Backups

A backup is one encrypted file with the data of everybody. It opens with the passphrase that was valid when it was made, or with the recovery key. Without both, nobody can open it.

## Regular backups

The administrator opens "Settings", "Backups" on the computer that the program runs on, and chooses

- **a folder** that exists, best on another disk. A folder inside the data directory is refused. The page says when the folder is on the same disk as the data, where the system tells this: two parts of one disk look like two disks.
- **how often:** every day, week or month, or only on request.
- **how many to keep.** Once a new backup is verified, the oldest ones beyond this number are deleted. The program deletes only files that it wrote itself and that have not changed since; it keeps a list. Files in an earlier folder stay when you choose another one.

The program makes them while it runs and somebody has unlocked the data since the start; a missed one follows as soon as that is so. People go on working meanwhile. "Back up now" makes one at any time. From other devices, the administrator only sees whether the backups are in order.

If a backup fails or is overdue, the overview of the administrator says so, and the page says why. Earlier backups stay as they are:

| Reason | What to do |
| --- | --- |
| The folder does not exist | Connect the disk. The program looks for it every minute |
| None of the earlier backups is in the folder | Is another disk connected, or none? The place of a disk can exist without it. If you moved the files yourself, save the settings again |
| The program cannot write into the folder | Correct its access rights |
| The disk is full | Make room, or keep fewer. There must be room for one backup more than you keep, and for a copy of the data in the data directory while a backup is made |
| The data is damaged | Keep the earlier backups, stop the program, and run `moolah check` |

For all but the first two, the program tries again after an hour.

A backup on the same computer protects against mistakes, not against fire or theft. Keep one somewhere else from time to time.

## By hand

Only one process can use the data, so stop the program before these commands.

```sh
moolah backup --output /media/usb/2026-12-24.backup
```

## Restoring

```sh
moolah restore --input FILE --data-dir NEW_FOLDER             # asks for the passphrase
moolah restore --input FILE --data-dir NEW_FOLDER --recovery  # asks for the recovery key, and for a new passphrase
moolah serve --data-dir NEW_FOLDER
```

Restoring never replaces data; it needs a folder without any. The restored instance makes no regular backups until the administrator chooses a folder. Otherwise two copies of one instance would look after the same files. Everybody has to sign in again.

Everything else is as it was when the backup was made. If something changed since for a reason, do it again after restoring:

- change passwords that were changed,
- block people and remove members, as before,
- end agents whose key somebody else could have, and withdraw invitations.

## Checking

```sh
moolah check --data-dir FOLDER
```

reads the whole data and changes nothing: the file itself, the references between records, the balance of every entry, reversals, movements, budgets, members, and the triggers that protect all this. It names records only by their IDs, so the output can be shown to somebody who helps. With 100,000 entries it takes about ten seconds, with 300,000 about half a minute.

```sh
moolah compare --data-dir FOLDER --other NEW_FOLDER
```

tells whether two data directories contain the same: people, spaces, accounts, entries, notes, imports, budgets, agents and the audit trail, everything except who is signed in and when. Use it to try whether a backup is worth something: make one, restore it to a new folder, and compare before you work with either. It lists for each kind of record how many differ, with their IDs and the names of the fields that differ, but not what is in them.

## Backups before an update

If a new version changes how the data is stored, it first writes a backup to `backups/` in the data directory. The newest three stay.

## Limits

- Changing the passphrase does not change earlier backups.
- Other users of the computer cannot open the file of a backup, unless it is on a disk without access rights (such as FAT or exFAT) or in a network folder. Without the passphrase or the recovery key it says nothing to them anyway. After installing Windows again, an administrator can open earlier backups: copy the file to a folder of your own first.
- What you delete, such as the file of a statement, remains in earlier backups.
- Backups detect changes to them. But whoever can write to the folder can delete them, or put an older one there.
- Two disks that take turns under the same path are not recognized as such: after each change, save the settings again. The program then no longer looks after the files of the other disk.
- The program never sends a backup anywhere. If the folder is synchronized by another program, that one does.
- Tried with a full disk, a missing folder, and a program that was killed. A power failure and a disk that is pulled out while writing were not tried, nor were network drives.
