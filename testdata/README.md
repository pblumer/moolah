# Test data policy

Only synthetic or irreversibly anonymized files belong here. The files in `pdf` are invented; `spikes/0012-pdf/testdata/generate.py` writes them. `cumulus.py` and `generate.py` write those in `statements`.

- Invent names, IBANs, card numbers, references and merchants. Never edit a real statement into a fixture.
- State in the pull request how a fixture was generated and which totals are expected, computed independently of the importer.
- `.gitignore` blocks statement formats everywhere except in this directory. That is a safety net, not a review.
- If real data is committed by accident, stop and tell the owner: deleting the file does not remove it from the Git history.
