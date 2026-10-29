---
url: https://sf-demo.service-now.com/kb_view.do?sysparm_article=KB0020002
updated: 2026-08-01
---
# Louisiana Data Call

The Louisiana statistical data call, submitted annually to the **Louisiana
Department of Insurance (LDI)**. Covers personal residential property and
personal auto exposure written in Louisiana.

The pipeline that produces it is shared across states and described in the data
call pipeline document. The data elements Louisiana requires and the rules
applied to them are Louisiana-specific and live in the Louisiana processing
rules document. The reports built from those elements are listed, with their run
order and dependencies, in the Louisiana report catalog.

## Scope

- Covers all policies with a Louisiana risk location, regardless of where the
  policyholder resides
- Personal residential property and personal auto only; commercial lines are
  reported through a separate LDI filing that this data call does not feed
- Reporting period is the prior calendar year, January 1 to December 31
- Surplus lines business is out of scope and excluded at extract

## Submission deadline

The Louisiana data call is submitted to the LDI by **March 1** each year,
covering the prior calendar year.

The internal schedule works backwards from that date:

- **January 15** — reporting period snapshot taken and extracts run
- **February 1** — all reports generated and published to QuickSight for review
- **February 15** — review complete, exceptions resolved or documented
- **March 1** — submission to LDI

The February 15 milestone is the one that slips. Validation exceptions on
parish-level exposure are the usual cause, because resolving them often needs
the underwriting team rather than the data team.

## Data sources

- Policy and premium data from the Redshift warehouse for current terms
- Historical terms from the mainframe extract, needed because LDI requires
  three years of loss history alongside current exposure
- Parish assignments from the geocoding service, applied at extract time rather
  than read from the policy record, since older policies predate parish coding
- Catastrophe loss coding from the claims warehouse, used to separate
  hurricane-related losses from attritional ones

## Redshift source extract

The current-term extract reads these conformed columns from the Redshift
warehouse. They are the raw inputs; parish, coastal zone and catastrophe
classification are enriched downstream and are not read from Redshift.

- `policy_number` — the policy identifier, and the key every other extract and
  report joins on
- `line_of_business` — personal residential property or personal auto; a row in
  any other line is dropped at extract, since the Louisiana data call covers
  only these two
- `coverage_code` — the coverage within the line, carried through to the
  coverage-breakdown and premium reports
- `written_premium` and `earned_premium` — both are pulled; LDI reports earned
  premium, but written is needed for the reconciliation back to the ledger
- `exposure_count` — in-force policy and location counts, aggregated to parish
  after geocoding
- `total_insured_value` — per-location insured value, the exposure measure that
  feeds the coverage-breakdown and the catastrophe model extract
- `paid_loss`, `incurred_loss` and `case_reserve` — current-term loss figures;
  the three-year loss history LDI requires comes from the mainframe, not here
- `policy_effective_date` and `policy_expiration_date` — used to place a policy
  in the reporting period and to compute earned exposure
- `risk_address`, `risk_zip` — the raw risk location; `parish_code` is assigned
  from these by the geocoding service at extract time, not stored on the policy
- `construction_type`, `year_built`, `roof_age_years` — property
  characteristics; `roof_age_years` is required on residential and drives the
  fortified-roof mitigation report

A column that is null where the Louisiana processing rules require a value
raises a validation exception rather than failing the extract, so reviewers see
every gap at once on the exceptions report.

## Contacts

- Business owner: the State Filings team, who own the relationship with LDI and
  sign off the submission
- Technical owner: Star, who own the pipeline and the report SQL
- Questions about what LDI is asking for go to State Filings; questions about
  how a number was produced go to Star
- LDI's own bulletins are the authority on requirements; where this
  documentation and a bulletin disagree, the bulletin wins and this
  documentation is wrong
