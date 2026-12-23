# Accessibility and languages

Status: M6.6 (2026-12-23). The target is WCAG 2.2, level AA. This is a report of its developers, not an audit. Automatic checks find only a part of the problems, and **no person who depends on it, and no screen reader, has tried the program yet**.

## What is checked with every change

`make browser` runs `web/test/browser/accessibility.test.ts` against the finished program, with an invented household that has something on every page.

| Check | Where |
| --- | --- |
| All rules of [axe-core](https://github.com/dequelabs/axe-core), also those for good practice | Every page and everything before signing in, at 320, 820 and 1280 pixels; each page also in a space without anything |
| Contrast of texts | Every page in all six appearances at 320 pixels; on the wider screens the pages take turns. `web/test/themes.test.ts` compares the colors of the themes themselves |
| Every control is reached with Tab, is in view while it has the focus, is not behind the navigation, and is visibly marked | Every page at 320 and 1280 pixels |
| The main tasks without a mouse: sign in, record, import, budget, approve, find, delete, sign out | One run. After each step something has the focus, and the result is in a place that screen readers read out |
| Size of controls (44 pixels), labels, nothing wider than the screen | Every page at the three widths, and every step of the other browser tests |
| Controls with the same name differ in what they belong to | The same |
| More space between lines, words and letters | Every page at 320 pixels |
| Empty pages lead on: a link, a button or a form | Every page of the empty space |
| Amounts, days and months | Fixed expectations for Swiss and German German, British and American English, with CHF, EUR, JPY (no decimals) and KWD (three) |

## What the automatic check reports although it is right

These are the only exceptions. They are in `accepted` in `web/test/browser/checks.ts`.

| Report | Reason |
| --- | --- |
| Contrast not known: texts in front of the drawing of the net worth | axe-core cannot measure in front of a drawing. `themes.test.ts` compares the colors of these texts with those of the drawing |
| Contrast not known: only an arrow or a dash | It has the color of the other texts |
| Name differs from the visible text: arrows that move a rule | An arrow cannot be said, so the name is "Move up" or "Move down" |
| Headings without cells in the budget | Titles of groups are rows without amounts |
| Contrast not known: parts of a wide table that a narrow screen cuts off | They are measured on the wide screen |

## Decisions

- **The title of the tab names only the kind of page**, such as "Account – Moolah". Browsers keep titles in their history, where names of accounts, goals or spaces do not belong. The heading has the name.
- After an action the focus stays where it was. If that is gone, it goes to what took its place, to the next row, or to the title of the page. Deleting and similar steps ask again, and the focus is on the answer.
- An error is read out. If it belongs to one field, that field gets the focus and is marked as wrong.
- Drawings are hidden from screen readers. Beside each there is a text or a table with the same amounts.
- The choice of a day or month and the messages about empty fields come from the browser, in the language of the browser.

## Tried by hand

Nothing with a screen reader so far. The developer looked at what Chrome hands over to screen readers (the accessibility tree) on 15 pages, and corrected what was unclear there. That shows names and order, not how it sounds or whether it is pleasant to use.

| Not tried | Planned |
| --- | --- |
| VoiceOver on an iPhone, TalkBack on Android | One task in M6.11, with a real device |
| NVDA or JAWS on Windows, VoiceOver on macOS, Orca on Linux | Open |
| Browsers other than Chrome and Chromium | Open; phones in M6.11 |
| Voice control, switches, screen magnifiers | Open |
| People who depend on any of this | Open |

With the contrast colors of the system (Windows) the pages were looked at once, in Chrome with simulated colors.
