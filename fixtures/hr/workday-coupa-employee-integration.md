---
url: https://wd5-impl.workday.com/sf_demo/d/workday-coupa-integration
updated: 2026-12-16
---
# Workday to Coupa Integration (Employee Feed)

The Workday to Coupa Integration sends employee details from Workday to Coupa
every day. Workday does not send the file to Coupa directly: it sends it to
Coupa AWS Middleware, and the middleware then delivers the file to Coupa. This
keeps Coupa's user and approver data in step with Workday.

## Overview

- **Integration name:** Workday to Coupa Integration
- **Source system:** Workday
- **Intermediate system:** Coupa AWS Middleware
- **Target system:** Coupa
- **Direction:** outbound, Workday to Coupa AWS Middleware to Coupa
- **Purpose:** send employee details so Coupa has current employees, their
  managers and their locations
- **Data owner:** Workday (HR) is the system of record; Coupa never originates
  a change to this data

## How the data flows

1. Workday generates the employee file from current worker data.
2. Workday sends the file to Coupa AWS Middleware.
3. Coupa AWS Middleware receives the file and passes it on to Coupa.
4. Coupa loads the file and updates its employee records.

If the file reaches the middleware but not Coupa, the problem is in the
middleware-to-Coupa step, not in Workday.

## Schedule

- **Frequency:** daily, once a day
- Each run sends current employee details, so a change made in Workday shows
  up in Coupa after the next daily run, not immediately.
- A missed run is caught up by the next day's run, since every file carries
  the current employee details.

## Fields sent

Workday sends these fields for each employee:

- **Manager ID** — the employee ID of the employee's manager, used by Coupa
  for approval routing
- **Emp ID** — the Workday employee ID, the key used to match each record
- **Date** — the effective date of the record
- **First Name** — the employee's first name
- **Last Name** — the employee's last name
- **Location** — the employee's work location
- **Office Address** — the address of the employee's office

Only these seven fields are sent. Compensation, tax and bank details are not
part of this feed.

## Contacts and support

- **Workgroup:** WG7891
- **Contact list:**
  - Amit Kumar
  - Vrishesh Shukla
  - Subhash
- Raise issues with the Workday to Coupa Integration as a ticket to workgroup
  WG7891.
- If the issue is in the middleware-to-Coupa step, the Coupa AWS Middleware
  team may also need to be involved.
