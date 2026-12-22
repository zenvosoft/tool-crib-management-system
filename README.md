# Tool Crib Management System

Runs the counter of a tool crib: who has which tool, what is in each bin, which gauges are in
calibration, what was used on which job, and what has to be bought.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run
through its pages, forms and API with test data. It has not been used in production: try it with your
own data and devices first.

## Features

- **Cutting tools** are stocked by quantity with bin, minimum, maximum, pack size and average cost.
  Every change writes a line in the stock ledger, and the sum of the lines is the stock. The item page
  and the dashboard warn if the two ever differ. An issue that would take stock below zero is refused.
- **Gauges** are tracked one by one with calibration interval, due date and certificates. A gauge that
  is past its due date, in quarantine or out for calibration cannot be issued, and its return date
  cannot be later than its calibration date. After a failed calibration, the gauge page lists where it
  was used since the pass before it, also after the gauge has passed again.
- **Issues and returns** go to a person, for a job and a machine. Returns are booked as good, worn,
  broken or lost, in parts if needed. Good pieces go back into stock, the rest stays charged.
- **Stock counts** need a reason for any difference, and are refused if stock moved while you counted.
  There is a printable count sheet in bin order.
- **Reordering** suggests quantities from the minimum and maximum and puts them on draft purchase
  orders by supplier. Orders go from draft to ordered, partially received and received. They can be
  cancelled, or closed short when the rest will not come.
- **Reports** cover usage and cost by job, person, machine or tool, overdue returns and the stock ledger,
  with CSV export.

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

## Run it

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8005. On the first start, the console prints a setup code for creating the
administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8005` | Address to listen on. Use `0.0.0.0:8005` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the database. Back it up, or use "Download backup" |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

Use HTTPS when the application is reached over a network.

Start with suppliers, then cutting tools and gauges, then people. People who draw tools need a badge
number but no login.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Viewer |
| Issue a tool | `/issue` | Crib attendant |
| Returns and open issues | `/issues` | Viewer |
| Cutting tools | `/items` | Viewer |
| Gauges | `/gauges` | Viewer |
| Reorder | `/reorder` | Viewer |
| Purchase orders | `/orders` | Viewer |
| Stock ledger | `/movements` | Viewer |
| Usage and cost | `/reports/usage` | Viewer |
| People | `/people` | Viewer |
| Suppliers | `/suppliers` | Viewer |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Viewer | Read everything |
| Crib attendant | Also issue, take returns, scrap, receive deliveries, change gauge status, manage people |
| Crib supervisor | Also manage tools, gauges and suppliers, record calibrations and counts, create and place orders |
| Administrator | Also manage users, API tokens, the audit trail and backups |

## API

An administrator creates tokens under "API tokens". Use a crib attendant token for a vending machine.

    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8005/api/v1/items?level=low"
    curl -H "Authorization: Bearer TOKEN" "http://127.0.0.1:8005/api/v1/gauges?cal=overdue"

    curl -X POST http://127.0.0.1:8005/api/v1/issues -H "Authorization: Bearer TOKEN" \
      -d '{"badge":"1042","tool":"DR-0850","qty":2,"job":"J-7731","machine":"VMC-3","ref":"vend-000123"}'

    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8005/api/v1/issues/1
    curl -X POST http://127.0.0.1:8005/api/v1/issues/1/return -H "Authorization: Bearer TOKEN" -d '{"good":1,"broken":1,"ref":"ret-000123"}'

Send a unique `ref` with each issue. If the same `ref` is sent again, the first issue is returned with
status 200 and nothing is booked twice. Send `due` as `YYYY-MM-DD` when the tool has to come back.
A return takes a `ref` in the same way; without one, a repeated return is booked again. A refused
request answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/items` | Viewer |
| GET | `/api/v1/gauges` | Viewer |
| POST | `/api/v1/issues` | Crib attendant |
| GET | `/api/v1/issues/{id}` | Viewer |
| POST | `/api/v1/issues/{id}/return` | Crib attendant |
<!-- /endpoints -->

## How the numbers are worked out

- Average cost after a delivery = (stock × old cost + received × price) ÷ new stock.
- Cost of an issue = (issued − returned good) × average cost at the moment of issue. Tools still out
  count as used until they come back.
- Reorder when stock + on order + on draft orders ≤ minimum. Quantity = maximum − that sum, rounded up to
  full packs, so the stock can end up slightly above the maximum.
- Breakage = broken ÷ (issued − returned good) × 100.

## Limits

- Orders are not sent to suppliers and no emails are sent. Print the order page.
- One currency, which is not named. No taxes or invoices.
- Gauges are not bought through purchase orders, and regrinding of worn tools is not tracked.
- The expected delivery date of a placed order cannot be changed.
- More pieces than ordered cannot be received. Book the extra ones with a stock count.
- One crib. There are no transfers between cribs.
- One server process per data folder. The database is held in memory, so it suits one plant rather
  than a whole group.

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
