# Label Printing Management System

Controls what is printed on labels and who may print it. Templates have versions that a second person approves. Product
names, GTINs and texts come from approved item data. Lots, dates and serial numbers are asked for, calculated or counted
for each job. At the end of a job, every label that came out of the printer is used, destroyed, kept or explained.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by unit tests and an automated run
through its pages, forms and API with test data. Printing over the network was checked against the practice printer
inside the application only, not against a real label printer, and no barcode was graded. It has not been used in production.

## Features

- Label designer with text, lines and boxes, GS1-128, Code 128 and EAN-13 barcodes, placed in millimetres. A click on the drawing sets the position.
- Preview with real item data and the longest possible values. It warns about text that does not fit, bars that are too narrow or too low, missing quiet zones, and anything beyond the edge.
- Template versions: draft, review, approved, superseded, withdrawn. The page lists every difference from the version before.
- Data fields that you define, for example GTIN, net content, storage text or origin, with length, check digit and list rules.
- Item data that changes only by proposal and approval. The label is drawn with the new data before anybody approves it.
- CSV import of item data. Every line with a difference becomes a proposal.
- Variables of a template: typed, chosen from a list, date typed, date calculated from a base date, or counter.
- Items can be printed only on the templates that are allowed for them.
- Print jobs with a first label that another person scans before the rest is printed.
- Three ways to print: ZPL over TCP to a network printer, a browser page with one label on each page, or a ZPL file or API for another program.
- The roll in each printer is recorded. A job refuses to print on the wrong label stock.
- Reprints only with a reason and the consent of a label manager, with the same numbers as the original.
- Account of each job: issued, used, destroyed, kept and difference, with a limit above which a manager has to close it.
- Reports of waste, unexplained labels, reprints and reasons by template, printer and person, with CSV export.
- Practice printer inside the application that reports missing labels, missing ribbon, an open head or a pause when you ask it to.

## Rules and formulas

- **Second person:** nobody approves his own template or item data, releases a job that he prepared, or allows a reprint that he asked for. A setting turns this off.
- **What stops a job:** a new approved version of its template, new approved data of its item, a withdrawn version, or another roll in the printer. A reprint uses the version and the data of the original job, unless that version was withdrawn.
- **Calculated date** = base date + months + days, and then the last day of that month if the variable asks for it. A month stays inside the month reached: 31 January plus one month is the last day of February.
- **Counters** belong to the template and continue through all versions. A job takes its numbers when its first label is printed. They are not given to another job, even if the job is cancelled.
- **First label** has the numbers of label 1. It counts as issued, so it has to be destroyed or filed.
- **Issued** = labels printed + first labels. **Difference** = issued − used − destroyed − kept.
- **Waste** = destroyed ÷ issued. **Unexplained** adds up the differences of all jobs without their sign.
- **GS1-128:** the application reads `(01)...(17)...(10)...`, tests lengths, dates and check digits, adds FNC1 where a field has no predefined length, and allows 48 characters.
- **Text width** is an estimate from the letter height. The text is broken at spaces into lines. It is never cut off; a warning appears instead.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8106 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8106` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

## First steps

1. Add two users with the role Label manager, because approval needs two people.
2. Add the label stock with the size of one label, then the printers, and record which roll is in each.
3. Define the data fields. Use `gtin` for the GTIN of the labelled unit.
4. Propose an item and let the other manager approve it.
5. Add a template. Define its variables first, for example `lot`, `best` and `sn`, then place the elements.
6. Submit the template, let the other manager approve it, and allow it on the page of the item.
7. Prepare a job, print the first label, let somebody else scan it, print, and account for the labels.
8. Print a test label on every real printer, measure it and check the barcode with a verifier before you use it on goods.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Print jobs | `/jobs` | Viewer |
| Items | `/items` | Viewer |
| Templates | `/templates` | Viewer |
| Printers and stock | `/printers` | Viewer |
| Data fields | `/fields` | Viewer |
| Reports | `/reports` | Viewer |
| Settings | `/settings` | Label manager |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Viewer | see everything, export |
| Label operator | propose item data, record rolls, prepare, release, print and close jobs, ask for reprints |
| Label manager | also label stock, printers, data fields, templates, approvals, reprints, settings, close jobs with a large difference |
| Administrator | also users, API tokens, audit trail, backup |

## API

An ERP system can hand over item data and jobs. A print program can collect the ZPL of printers with the way to print
"ZPL file or API". Create a token with the role of the label operator.

    TOKEN=...
    BASE=http://127.0.0.1:8106/api/v1

    # propose item data; fields that are not sent stay as they are
    curl -X PUT $BASE/items/JAM-ST -H "Authorization: Bearer $TOKEN" \
      -d '{"name":"Strawberry jam 12 x 340 g","reason":"ERP change 4711","values":{"net":"12 x 340 g"}}'

    # prepare a job; the first label is still released by a person
    curl -X POST $BASE/jobs -H "Authorization: Bearer $TOKEN" \
      -d '{"item":"JAM-ST","template":"CASE","printer":"AGENT","quantity":120,"order":"PO-90","base_date":"2026-01-31","values":{"lot":"L2609"}}'

    curl $BASE/jobs/J00007 -H "Authorization: Bearer $TOKEN"

    # collect waiting labels, print them, and say how many came out
    curl "$BASE/deliveries?printer=AGENT" -H "Authorization: Bearer $TOKEN"
    curl $BASE/deliveries/11/zpl -H "Authorization: Bearer $TOKEN" -o labels.zpl
    curl -X POST $BASE/deliveries/11/confirm -H "Authorization: Bearer $TOKEN" -d '{"came_out":120}'

Errors are answered with 422 and `{"error":"..."}`. The delivery of ZPL ends with the confirmation; after that the labels need a reprint.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/items/{code}` | Viewer |
| PUT | `/api/v1/items/{code}` | Label operator |
| POST | `/api/v1/jobs` | Label operator |
| GET | `/api/v1/jobs/{number}` | Viewer |
| GET | `/api/v1/deliveries` | Viewer |
| GET | `/api/v1/deliveries/{id}/zpl` | Label operator |
| POST | `/api/v1/deliveries/{id}/confirm` | Label operator |
<!-- /endpoints -->

## Limits

- Not tested with a real printer or a barcode verifier. Fonts, darkness and speed depend on the printer. The preview and the printed text use an estimate of the letter widths.
- Printers need ZPL II. EPL, TSPL, IPL and printer drivers are not supported, except by printing from the browser. When you print from the browser, the scale has to be 100 %, and the printer driver decides how exact the bars are.
- A raw TCP connection does not confirm that labels came out. The application counts what it sent, and the account at the end of the job has to show the rest.
- No pictures, logos, QR codes, Data Matrix or turned text. Fixed graphics have to be preprinted on the roll.
- Fonts of the printer may lack letters of some languages. Text is sent as UTF-8.
- The application does not know which texts, dates or sizes a law or a customer asks for. Templates, fields and barcode limits are yours to set: check them against the current GS1 General Specifications and the rules of your markets.
- Approvals are recorded with user name and time. They are not electronic signatures, and no compliance with a regulation such as 21 CFR Part 11 is claimed.
- A job has at most 100,000 labels, or fewer by setting, and one delivery at most 1,000. There is no email and no ERP connection other than the API.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
