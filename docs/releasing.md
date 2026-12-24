# Making a release

For the product owner. The workflow [Release](../.github/workflows/release.yml) builds the files and creates a **draft**. It never publishes, and never changes a release or a draft that exists.

## Create the draft

1. CI on `main` is green for the commit. The workflow does not run the tests again, except the launch test.
2. On GitHub: "Actions", "Release", "Run workflow", branch `main`, and a version such as `v0.7.0-beta.1`. Or `gh workflow run release.yml -f version=v0.7.0-beta.1`. A tag that starts with `v` starts it, too. With a hyphen in the version, the draft is marked as an early version.

| Job | What it does |
| --- | --- |
| Build, twice | `make release` on two computers with different processors, in different folders and without a cache |
| Compare | Stops if a single byte differs |
| Launch, six times | Starts each file on its own system and runs `test/smoke` against it. A failed launch stops the release |
| Draft | Confirms the origin of all files (artifact attestation), and which components they contain; runs the checks from [install.md](install.md) against the files and a changed copy; creates the draft |

If GitHub has no computer for a system, which happens with macOS, the draft names it as not tried. To try again, delete the draft and choose "Re-run failed jobs".

**The confirmation of the origin is public at once and for good**, also for a draft that is never published: it goes to a public register (Sigstore) and contains the name of the repository, the commit, and the names and checksums of the files.

## Publish it

1. Read the draft: is every system launched, or named as not tried? Add what is new, and what to know before updating.
2. Download one file and check it as described in [install.md](install.md#check-the-file).
3. Choose "Publish release". GitHub then adds the tag to the commit of the draft.

If a published version has a serious mistake, do not replace its files. Say so in its text, and publish a new version.

## If a build differs

`make release` uses exactly the Go version of `go.mod`, ignores the settings of the computer, and leaves out names of folders and the state of the repository. `internal/release` refuses files that were built in another way. So a difference comes from a tool or a file that is not pinned, or somebody changed something: find out which file differs and why before you go on.
