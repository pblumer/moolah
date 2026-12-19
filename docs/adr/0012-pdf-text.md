# ADR-0012 — Reading text from PDF statements

Date: 2026-12-19
Status: Proposed. Nothing of it is part of the program yet.

## Context

Viseca only offers PDF statements, so the beta needs them. A PDF has no rows or columns, only letters at positions. Files come from outside and can be hostile. ADR-0001 requires one executable without CGO and without other programs.

## Options

| | A: `seehuhn.de/go/pdf` v0.8.0 | B: `ledongthuc/pdf`, commit of 2026-12-09 | C: PDFium as WebAssembly, `go-pdfium` v1.22.0 with `wazero` v1.12.0 | D: no PDF yet |
| --- | --- | --- | --- | --- |
| License | BSD-3-Clause, with Apache-2.0 and OFL parts | BSD-3-Clause | MIT, Apache-2.0, BSD | - |
| Limits against hostile files | Built in: memory, depth, sizes | Some | The sandbox | - |
| Maintained by | One person, very active | Few, slowly | A company; PDFium itself by Google | - |

Not compared: `pdfcpu` does not read text with positions; `go-fitz` needs a native library and is AGPL; `unipdf` is commercial; `rsc.io/pdf` is archived, and `dslipak/pdf` has the same origin as B.

## Evidence

Code: [`spikes/0012-pdf`](../../spikes/0012-pdf). Run `go test -v .` there; `CANDIDATES=seehuhn` limits it to option A. All statements are invented: 60 payments with umlauts, foreign currency and trailing minus signs, written by Chromium, Ghostscript, qpdf and by hand. Measured on linux/amd64 with 20 threads. Option A gave the same results on Linux, macOS and Windows runners in CI run 50513295438, including ending processes and the memory limit.

| Check | A | B | C |
| --- | --- | --- | --- |
| Six readable files, 60 rows each | All rows right | Right in one file; dates and words torn apart in four, one refused | All rows right |
| Text inside of drawings ("form XObjects") | Right with 25 lines of our own; the library only reports them | Missing, without a message | Right |
| Invisible text | Left out | Read like other text | Read like other text |
| Scan, password | No text; refused | No text; refused | No text; refused |
| Letters without a table of their meaning | All reported as unknown | Partly unknown, partly wrong letters | Partly unknown, partly wrong letters |
| 19 hostile files, 10 s each | No crash; one stopped by our memory limit | 2 crashes, 2 stopped by our memory limit | No crash; 3 too slow |
| Damaged at random | No crash in 3,000; about 1% stopped after 10 s | 706 crashes in 3,000 | No crash in 60 |
| Usual time and memory | 0.02-0.05 s, 20 MB | 0.1 s, 14 MB | 6-14 s, 330 MB; about 1 s with the interpreter |
| Added to an executable, linux/amd64 | about 13 MB | about 1 MB | about 10 MB |

Two findings about option A decide how it has to be used:

- **It can run forever.** With some damaged files, rebuilding the index of the file does not end (`decodeObjStmIndex`). Such a call cannot be stopped from outside within the same process.
- **It leaves out what it cannot read, on purpose and without telling.** Of 1,500 damaged files, 586 gave missing or changed rows without an error, and 102 no text at all. With a check of our own before reading, 2 and 8 were left: everything a page needs has to exist, and compressed parts have to match their checksum.

200 pages with 459,500 letters take 1 s.

## Proposed decision

1. **Option A**, pinned to one version, behind `internal/importer`. Updates need the tests of the spike, which become tests of the program.
2. **A process of its own.** The program starts its own executable with a hidden command, gives it the file on the standard input and reads lines of cells from the standard output. That process gets no keys, no data directory, no passphrase and an empty environment. It is ended after 10 seconds; it ends itself above 256 MB. Its output has a size limit and is checked like any other input. One runs at a time.
3. **Strict.** Refused with a clear message: password protection, files without text (scans), unknown letters, missing or damaged parts, more than 200 pages or 500,000 letters. Restrictions on printing or copying do not matter, because the file opens without a password.
4. **Only known layouts.** A PDF can only be imported with a profile made for it (M2.8). There is no general PDF import. A profile has to compare its rows with the totals printed in the document; if they differ, nothing can be booked. This also catches losses that the strict check misses.
5. **No OCR.**
6. **First step after acceptance:** `moolah structure` reads PDF files the same way and writes positions and patterns without content. The Viseca profile needs such a report.

## Consequences and residual risks

- Text can be white, covered or outside of the page. All options read it, so a forged statement can show something else than it contains. The person checks the rows, and the totals have to fit; this is no proof that a document is genuine.
- The library depends on one person and is before version 1. It changed from GPL-3.0 to BSD on 2026-11-10; that version and later ones are usable under BSD. If it is given up, option C can replace it behind the same process.
- The memory limit is measured every 2 ms, so it is not a hard limit. The process is not shut off from files and network by the operating system; Go code is memory-safe, which makes taking it over unlikely, but not impossible.
- The strict check may refuse statements that other programs open. Only real layouts will show that; none has been tested.
- The executable grows from about 18 to about 31 MB.
- Tables on pages with turned text are not read; a profile has to expect that.

If this is not accepted, option D applies: the program says that PDF is not supported, and Viseca statements are recorded by hand.
