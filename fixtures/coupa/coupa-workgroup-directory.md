---
url: https://sf-demo.coupahost.com/middleware/workgroup-directory
updated: 2026-10-04
---
# Coupa Middleware Workgroup Directory

The support workgroup, single point of contact (SPOC), and how to reach the team
that owns the Coupa AWS Middleware integrations. Use this when you need to raise
or route a ticket to the right group.

## Workgroup and contacts

- **Workgroup ID:** WG1111
- **Workgroup name:** Coupa AWS Middleware Support
- **Team:** Coupa AWS Middleware (Middleware Platform team)
- **SPOC (single point of contact):** Priya Nair
- **SPOC email:** priya.nair@example.com
- **Support channel:** `#coupa-middleware`
- **Support hours:** Monday–Friday, 08:00–18:00 CT
- **Paging:** PagerDuty service `coupa-aws-middleware` for after-hours incidents

## Ticket routing

- Assign incidents and requests for Coupa middleware integrations to workgroup
  **WG1111**.
- The SPOC, Priya Nair, is the first contact for status, prioritization, and
  escalation of anything assigned to WG1111.
- Business-hours questions go to `#coupa-middleware`; genuine outages page the
  PagerDuty rotation.

## Source code repositories

All Coupa AWS Middleware integrations live in one GitLab group. Use these links
when you need the code, merge requests, or pipeline history for an integration.

- **GitLab group:** https://gitlab.example.com/integrations/coupa-aws-middleware
- **Main repository:** https://gitlab.example.com/integrations/coupa-aws-middleware/coupa-middleware
- **PIR payment router:** https://gitlab.example.com/integrations/coupa-aws-middleware/pir-payment-router
- **PO flip service:** https://gitlab.example.com/integrations/coupa-aws-middleware/po-flip-service
- **ServiceNow sync (incident, request, product):** https://gitlab.example.com/integrations/coupa-aws-middleware/servicenow-sync
- **Default branch:** `main`; every merge to `main` runs the GitLab CI pipeline
  that deploys to the non-production AWS account first
- **Repository owner:** Priya Nair (WG1111)
