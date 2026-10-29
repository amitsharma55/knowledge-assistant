---
url: https://sf-demo.service-now.com/kb_view.do?sysparm_article=KB0020000
updated: 2026-10-29
---
# Data Call Catalog

The master list of every state statistical data call STAR produces, the
regulator each is filed with and its annual deadline. Use this to see at a
glance which data calls are documented; each state's scope, required data
elements and reports live in that state's own overview, processing rules and
report catalog.

## State data calls

STAR produces nineteen state data calls:

- **Alabama** — Alabama Department of Insurance; due June 30
- **California** — California Department of Insurance (CDI); due September 30
- **Connecticut** — Connecticut Insurance Department (CID); due August 31
- **Florida** — Florida Office of Insurance Regulation (FLOIR); due April 30
- **Georgia** — Georgia Office of Insurance and Safety Fire Commissioner; due
  July 31
- **Kentucky** — Kentucky Department of Insurance (DOI); due July 20
- **Louisiana** — Louisiana Department of Insurance (LDI); due March 1
- **Maryland** — Maryland Insurance Administration (MIA); due August 15
- **Massachusetts** — Massachusetts Division of Insurance (DOI); due October 15
- **Mississippi** — Mississippi Insurance Department (MID); due June 15
- **Missouri** — Missouri Department of Commerce and Insurance (DCI); due
  March 31
- **New Jersey** — New Jersey Department of Banking and Insurance (NJDOBI); due
  September 1
- **New York** — New York Department of Financial Services (NYDFS); due
  November 30
- **North Carolina** — North Carolina Department of Insurance (NCDOI); due
  October 31
- **Oklahoma** — Oklahoma Insurance Department; due May 31
- **South Carolina** — South Carolina Department of Insurance; due August 20
- **Tennessee** — Tennessee Department of Commerce and Insurance (TDCI); due
  April 15
- **Texas** — Texas Department of Insurance (TDI); due May 15
- **Virginia** — Virginia Bureau of Insurance; due September 15

All nineteen run on the same shared pipeline; what differs per state is the
scope, the required data elements and the reporting package. California,
Florida, Louisiana and Texas also have a separate processing-rules document,
and Louisiana and Texas additionally have a report-catalog document; the rest
are documented in their overview alone.

## Shared and reference documentation

These apply to every data call and are not state-specific:

- **Data call pipeline** — the shared extract, stage, report and publish stages
- **Data call data dictionary** — the common fields collected for every state
- **Validation framework** and **error codes** — pre-submission checks and the
  pipeline-level failure codes
- **Reconciliation** — tying each package back to the financial ledger
- **SLA**, **scheduling calendar** and **source systems** — service levels, the
  master calendar, and the systems the pipeline reads from
- **Access control**, **submission portal**, **restatement policy**,
  **historical archive** and **change management** — governance and operations

## Statutory reporting beyond the state data calls

STAR also produces statutory and analytical outputs that are not state data
calls:

- **MCAS** — the Market Conduct Annual Statement, filed annually through the NAIC
- **NAIC annual statement** — STAR supplies the state-page premium and loss
  exhibits
- **Catastrophe model inputs** — the exposure extract feeding the third-party
  catastrophe model
- **Fraud referral feed** — suspected-fraud claim referrals sent to the NICB and
  state fraud bureaus
