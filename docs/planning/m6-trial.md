# M6 trial by hand

This is the part of [M6.11](m6-plan.md#m611---trial-with-two-people-and-gate-evidence) that no automatic test can do: real devices, a real private network, a real restart, and ears instead of eyes. The product owner does it. The words in brackets are those of the German pages.

**Only invented data.** Use a data directory of its own, as below. Never use one that contains anything real, not even an instance that you only try things with. When you note the results, leave out names of devices, networks and people.

Any order is fine, and the parts can be done on different days. A step that fails is a result, too: write down what you saw, and go on with the next part.

You need a computer and a phone, and for part F a second look at the computer after a restart. It takes about an hour, without the time to set up Tailscale.

## A. Prepare

On the computer, in the folder of the repository, with the current `main`:

```sh
make build
mkdir -p ~/moolah-trial ~/moolah-trial-backups
cp bin/moolah ~/moolah-trial/moolah
~/moolah-trial/moolah serve --port 7430 --data-dir ~/moolah-trial/data
```

Another instance can go on running, because this one has a port and a folder of its own.

1. Open the link that the program shows. Choose an invented name, a password and a passphrase. Write the recovery key down.
2. Create two accounts with invented amounts in your private space, and record an expense with the note `Geheimnis`.
3. Create a shared space (Mehr, Raum, "Raum anlegen") and in it an account "Kasse" with 100.00.

- [ ] A1. The assistant was clear without other help.

## B. Reach it from the phone

Follow [Access from other devices](../remote-access.md), with Tailscale or one of the other ways. Tailscale is a service of another company and needs an account; if you do not want that, use a certificate of your own in the home network. End the program first, and start it with the address:

```sh
~/moolah-trial/moolah serve --port 7430 --data-dir ~/moolah-trial/data --public-url https://NAME
```

1. Before you enter the passphrase on the computer, open the address on the phone.
2. Enter the passphrase on the computer, and choose "Nochmals versuchen" on the phone.
3. Switch the phone to mobile data, with Tailscale switched off there, and open the address again.

- [ ] B1. The instructions were enough. If not: where did you get stuck?
- [ ] B2. Before unlocking, the phone says "Zuerst auf dem Computer öffnen".
- [ ] B3. Afterwards it shows the sign-in, without a warning about the certificate.
- [ ] B4. Outside of the private network the address does not work.

## C. A second person

1. On the computer, in the shared space: Mehr, Raum, Mitglieder, "Jemanden einladen", role to edit. Send the link to the phone.
2. Open it on the phone, read what it says about who can see what, and join with another invented name.
3. On the phone, record an expense of 12.50 in "Kasse". Search for `Geheimnis`, and look through the pages for anything of the first person's private space.
4. On the computer, load the shared space again.
5. On the phone, open the link of the invitation once more.

- [ ] C1. Before joining it was clear what the other person will see, and what the owner of the computer could see.
- [ ] C2. The phone shows nothing of the private space, and the search finds nothing.
- [ ] C3. The computer shows the expense, the new balance 87.50, and who recorded it.
- [ ] C4. The link does not work a second time.

## D. On the home screen

Follow [On the home screen of a phone](../remote-access.md#on-the-home-screen-of-a-phone).

1. Open it from the home screen and sign in. Record something, turn the phone, and use the back gesture.
2. Export the transactions of the shared space (Budget, "Als Datei exportieren"), and look where the file goes.
3. Switch on airplane mode and open it again. Switch it off, and choose "Nochmals versuchen".

- [ ] D1. It has the icon and the name, and opens without the address line.
- [ ] D2. Nothing is cut off or hidden behind the keyboard, the camera or the edge.
- [ ] D3. The export gives a file, and there is a way back to the page.
- [ ] D4. Without a connection it says "Moolah ist nicht erreichbar" and shows no amounts.

System and browser of the phone, with versions:

## E. One task with a screen reader

Do this once with the screen switched off or your eyes closed, on the phone or the computer.

| Device | Switch on and off | Most important gestures |
| --- | --- | --- |
| iPhone | Three times on the side button, after choosing VoiceOver in Settings, Accessibility, Accessibility Shortcut | Swipe right: next. Tap twice: choose |
| Android | Hold both volume keys for three seconds, after allowing this for TalkBack in the settings for accessibility | The same |
| Linux with GNOME | Super+Alt+S | Tab: next control. H: next heading |

The task: sign in, record an expense of 5.00 in "Kasse" with a category, and find out the new balance.

- [ ] E1. The task was possible without looking.
- [ ] E2. After saving, it was read out that it worked.
- [ ] E3. Every field and button said what it is for. Which ones did not?
- [ ] E4. Amounts and dates were read so that you understood them.

## F. A restart of the computer

Follow [Starting with the computer](../autostart.md) for your system, with the program, folder and options of part B. Then restart the computer, and sign in.

1. Open the address on the phone before you do anything on the computer.
2. Open `http://127.0.0.1:7430` on the computer and enter the passphrase.

- [ ] F1. The program runs after the restart without you starting it.
- [ ] F2. The phone says that somebody has to open it on the computer, and works afterwards, without joining again.

## G. A lost phone

On the computer, sign in with the name of the person on the phone, at the address of part B in a private window. Open Einstellungen, "Passwort und Geräte", and choose "Dort abmelden" next to the phone.

- [ ] G1. It was clear which entry is the phone.
- [ ] G2. On the phone, the next step leads to the sign-in and shows no more amounts.

## H. A backup, restored

1. On the computer, as the first person: Einstellungen, Backups. Choose the folder `moolah-trial-backups` in your home folder with its whole path, and "Jetzt sichern".
2. End the program and restore the backup into a new folder. Take the name of the file from the folder.

   ```sh
   ls ~/moolah-trial-backups
   ~/moolah-trial/moolah restore --input ~/moolah-trial-backups/FILE --data-dir ~/moolah-trial/restored
   ~/moolah-trial/moolah check --data-dir ~/moolah-trial/restored
   ~/moolah-trial/moolah serve --port 7431 --data-dir ~/moolah-trial/restored
   ```

3. Open `http://127.0.0.1:7431`, sign in, and look at the balances.

- [ ] H1. The balances are those from before.
- [ ] H2. You would trust yourself to do this without help after losing the computer.

## I. The warnings of macOS and Windows

Only with such a computer. Download the file for it from the draft `v0.7.0-trial.1` on the page Releases with a browser, signed in as the owner of the repository, and follow [Installing](../install.md). Try to start it once **before** the command that removes the mark. Do not switch off any protection for the whole computer.

- [ ] I1. The wording of the warning, and whether the instructions fit.
- [ ] I2. After the command it starts.

## J. Clean up

1. End the program, and undo starting with the computer and the passing on of Tailscale or Caddy, as their instructions say.
2. Remove the icon from the phone.
3. Delete the folders `~/moolah-trial` and `~/moolah-trial-backups`. Look into them first; they contain only what this trial made.

## Results

Not done yet. The findings, with the date and the kinds of devices, come here.
