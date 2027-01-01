# Arx

[![Tests](https://github.com/Jolls/arx/actions/workflows/test.yml/badge.svg)](https://github.com/Jolls/arx/actions/workflows/test.yml)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPLv3-blue.svg)](LICENSE)

Parts catalog, purchasing, and test-record management for an engineering/manufacturing shop. One Windows desktop app — single executable, no installer, PostgreSQL backend, running at `http://localhost:4568`.

![Screenshot: Parts view (default `/` route)](docs/screenshots/PartsView.png)

---

## What Arx is

Arx is a **part and quality-record-centric ERP** for engineering and manufacturing shops. Instead of bolting quality onto a parts database as an afterthought, Arx follows each part through its whole life — from the first drawing to the final tested assembly — and keeps a change-controlled record (future feature) at every step. A part number is designed and documented, purchased, received into a traceable lot, inspected, assembled from a bill of materials, and finally tested as an individual unit. At each stage the paperwork that proves what happened — the PO, the receipt, the inspection, the test results — lives in one place and traces back to the exact lots and parts it came from.

```mermaid
flowchart LR
    A["<b>Design</b><br/>part numbers<br/>drawings · BOMs"]
    B["<b>Purchase</b><br/>RFQs · POs"]
    C["<b>Receive</b><br/>into lots"]
    D["<b>Inspect</b><br/>incoming quality"]
    E["<b>Assemble</b><br/>build from BOM"]
    F["<b>Final Test</b><br/>per unit"]
    A --> B --> C --> D --> E --> F
```

The result is end-to-end traceability: pick up any finished unit and follow it back through the assemblies, lots, suppliers, and test records that produced it.

---

## Features

Arx is organized into a few sections, navigable from a single top nav bar:

- **Parts** — catalog with CSV export, create/edit/duplicate, BOM (view/edit/CSV export, rollup and build cost), where-used lookups, attachments (incl. paste-from-clipboard, preferred attachment), order history, price history and qty-break pricing tiers, stock adjustments/transactions, and manufacturer part cross-references.
- **Vendors** — supplier list, detail/edit, linked parts, PO history, attachments, folder browsing.
- **POs** — purchase order list with CSV export, create/edit/duplicate, status transitions, receiving, approvals, notes, print-to-PDF, folder browsing, and an RFQ workflow (create RFQ, add supplier quotes, compare, convert to PO).
- **Contacts** — list, detail, create, edit.
- **Records** — production test data capture for manufactured units. Engineers define test procedures as forms (steps with pass/fail criteria, spec limits, conditional visibility, result formats). Technicians fill them out per serial number, recording measured values and results. Records can be locked/approved, printed to PDF, bulk-locked, and include an image gallery. Form definitions keep a full edit history; records keep a per-record audit trail.
- **Settings** — DB connection, attachment/part categories, part numbering, company logo, named queries, user management, per-user preferences (e.g. default PO receiver/contact), backup, data-integrity utilities.

![Screenshot: Records / test form](docs/screenshots/records.png)

Cross-cutting: session-based login, local file/folder browsing for attachments, search/autocomplete across parts, suppliers, and contacts.

---

## Part categories

Every part has a category, which decides the tabs on its page and what Create RFQs does with it. This chart picks one of the built-in categories:

```mermaid
flowchart LR
    phys{{"Is it a<br/>physical item?"}}
    use{{"What is it for?"}}
    get{{"Do we buy it<br/>or build it?"}}
    from{{"How do we<br/>get it?"}}
    what{{"What is it?"}}

    phys -- Yes --> use
    phys -- No --> what
    use -- "Customers order it<br/>by this number" ---> CAT["<b>CAT</b><br/>Catalog Item"]
    use -- "Finished<br/>tooling" --> get
    use -- "Goes into something<br/>we build" --> from

    get -- Buy --> TOOL["<b>TOOL</b><br/>Tooling"]
    get -- Build --> FIXT["<b>FIXT</b><br/>Fixture"]

    from -- "Put together from our<br/>parts, can come apart" --> ASM["<b>ASM</b><br/>Assembly"]
    from -- "Made, modified or<br/>permanently joined" --> MFG["<b>MFG</b><br/>Manufactured"]
    from -- "Made outside to our<br/>drawing, their material" --> FAB["<b>FAB</b><br/>Custom Fabricated"]
    from -- "Bought as bulk<br/>material or supplies" --> RAW["<b>RAW</b><br/>Raw Material"]
    from -- "Bought off<br/>the shelf" --> BUY["<b>BUY</b><br/>Purchased"]

    what -- "Work we do" ---> OPS["<b>OPS</b><br/>Operation / Labor"]
    what -- "Work a vendor<br/>does" ---> SVC["<b>SVC</b><br/>Service"]
    what -- "Form that records<br/>test results" ---> FORM["<b>FORM</b><br/>Test Form"]
    what -- "Drawing" ---> DWG["<b>DWG</b><br/>Drawing"]
    what -- "Other document<br/>or digital file" ---> DOC["<b>DOC</b><br/>Document"]

    classDef make fill:#cfe2ff,stroke:#0a58ca,color:#052c65
    classDef order fill:#d1e7dd,stroke:#146c43,color:#0a3622
    classDef other fill:#e2e3e5,stroke:#6c757d,color:#212529
    class ASM,MFG,FIXT,CAT make
    class BUY,FAB,RAW,SVC,TOOL order
    class OPS,FORM,DWG,DOC other
```

- **Blue** is built from its own BOM. **Green** is bought, so Create RFQs can order it. **Grey** is neither.
- **Finished tooling** is a tool or fixture that is used to make or test parts but does not go into them. The parts that a fixture is built from follow the "Goes into something we build" path.
- **MFG parts** have a BOM but are Purchased: Create RFQs orders the part itself, not the parts on its BOM. For something you build in-house from parts you order, use ASM.
- **Welded, glued or bonded** parts are MFG when joining has made them one piece. If the whole can be taken apart again without damage, it is ASM, even with a few glued joints.
- To list a tool on the BOM of a part it helps make, give it a quantity of 0. It then shows on the BOM but is not ordered or added to the cost.

These are the default settings. They can be changed, and categories added, in Settings → Part Categories.

| Code | Label | Purchased | BOM | Orders | Pricing | Mfg Parts | Suppliers | Inventory |
|---|---|:-:|:-:|:-:|:-:|:-:|:-:|:-:|
| `CAT` | Catalog Item |  | ✓ |  |  |  |  | ✓ |
| `ASM` | Assembly |  | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `BUY` | Purchased | ✓ |  | ✓ | ✓ | ✓ | ✓ | ✓ |
| `FAB` | Custom Fabricated | ✓ |  | ✓ | ✓ | ✓ | ✓ | ✓ |
| `DWG` | Drawing |  |  |  |  |  |  |  |
| `DOC` | Document |  |  |  |  |  |  |  |
| `FORM` | Test Form |  | ✓ |  |  |  |  |  |
| `MFG` | Manufactured | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `OPS` | Operation / Labor |  |  |  |  |  |  |  |
| `RAW` | Raw Material | ✓ |  | ✓ | ✓ | ✓ | ✓ | ✓ |
| `SVC` | Service | ✓ |  | ✓ | ✓ | ✓ | ✓ |  |
| `TOOL` | Tooling | ✓ |  | ✓ | ✓ | ✓ | ✓ |  |
| `FIXT` | Fixture |  | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

---

## Build

Requires Go 1.27.5+ and a PostgreSQL database (TLS required).

```bat
cd arx_go
build.bat
```

Outputs `arx_go\Arx.exe`. Runs all tests and a vulnerability check (needs internet access) before building.

---

## First Run

1. Copy `Arx.exe` to a folder and run it. A tray icon appears.
2. Open `http://localhost:4568` in a browser.
3. The app redirects to `/settings` — enter your PostgreSQL connection details.
4. Connection settings are saved to `config\local.json`; the DB password is saved per-user to `%APPDATA%\Arx\local.json`. Neither is committed.

---

## Configuration

| Source | Notes |
|---|---|
| `.env` (repo root or `arx_go/`) | Non-secret config: `TEST_MODE`, `DEBUG_MODE` |
| `config/local.json` | Connection settings — always wins over env, gitignored |
| `%APPDATA%\Arx\local.json` | Per-user secrets (DB password, session secret) |

`DEBUG_MODE=true` opens a console window logging SQL queries and per-route round-trip counts/timings, and surfaces extra debug info in some pages.
`TEST_MODE=true` connects to the `ArxDev` database instead of production.

---

## Development

```powershell
# Unit tests (no DB required)
cd arx_go
go test ./...

# Integration tests (live ArxDev DB)
$env:ARX_TEST_DSN="postgres://user:pass@server:5432/ArxDev?sslmode=require"
go test -tags integration ./arx_go/...
# ...or use the test-mode connection saved via Settings instead of a DSN
$env:ARX_TEST_FROM_CONFIG="1"; go test -tags integration ./arx_go/...
```

See [`CLAUDE.md`](CLAUDE.md) for schema conventions, branching rules, and architecture decisions, and [`ROADMAP.md`](ROADMAP.md) for what's planned. Contributors are expected to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

---

## License

Copyright (C) 2026 Jolls and contributors. Licensed under the GNU Affero General Public License v3.0 — see [`LICENSE`](LICENSE).
