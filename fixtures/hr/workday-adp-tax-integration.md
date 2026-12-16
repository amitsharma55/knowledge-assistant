---
url: https://wd5-impl.workday.com/sf_demo/d/adp-tax-integration
updated: 2026-12-16
---
# ADP Integration (Workday to ADP Employee Tax Feed)

The ADP Integration sends employee tax details from Workday to ADP once a year.
Workday is the system of record for the data; ADP uses it for annual tax
processing and year-end filings. The feed is outbound only: ADP sends nothing
back to Workday through this integration.

## Overview

- **Integration name:** ADP Integration
- **Source system:** Workday
- **Target system:** ADP
- **Direction:** outbound, Workday to ADP
- **Purpose:** send employee tax details to ADP for annual tax processing
- **Data owner:** Workday (HR) is the system of record; ADP never originates a
  change to this data

## Schedule

- **Frequency:** annual, once a year
- **Run date:** the 2nd working day (business day) of January
- Because it runs on a business day rather than a fixed calendar date, the
  exact date moves each year with weekends and the New Year holiday.
- The run covers the tax year that has just closed, so all December payroll
  must be final before the feed runs.
- There is no daily or monthly run. A change to an employee's tax data during
  the year is not sent to ADP until the next annual run.

## Fields sent to ADP

Workday sends these fields for each employee:

- **Company Code** — the legal employing company the employee is paid under
- **Tax Code** — the tax code or jurisdiction applied to the employee
- **Employee ID** — the Workday employee ID, used by ADP as the key to match
  each record
- **Date** — the effective date of the tax record
- **Federal Tax** — the federal tax amount for the employee
- **SSN** — the employee's Social Security Number
- **Payroll Code** — the payroll group or pay group the employee belongs to
- **First Name** — the employee's legal first name
- **Last Name** — the employee's legal last name

Only these nine fields are sent. Addresses, bank details, compensation and
dependents are not part of this feed.

## Sensitive data handling

- The file contains SSNs, so it is classified as restricted PII.
- The file is encrypted in transit to ADP and is never sent by email.
- SSNs must not be pasted into tickets, chat or email when troubleshooting.
  Refer to an employee by Employee ID instead.

## Contacts and support

- **Workgroup:** WG12345
- **Contact list:**
  - Amit Kumar
  - Vrishesh Shukla
  - Kamal Kumar
- Raise issues with the ADP Integration as a ticket to workgroup WG12345.
- Because the feed runs only once a year, a failed January run is treated as
  urgent: contact the team directly as well as raising the ticket.
