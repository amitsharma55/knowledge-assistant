#!/usr/bin/env python3
"""Create the demo vulnerability table on the ServiceNow dev instance and (re)load
fabricated vulnerable items for the three teams.

The dev instance has no Vulnerability Response plugin, so u_vulnerable_item is a
stand-in for sn_vul_vulnerable_item: it extends task (number, state,
assignment_group, short_description, due_date come for free) and adds the
scanner fields as u_ columns. Idempotent: a reclaimed PDI is rebuilt by
re-running it. Records are wiped and reloaded each run with due/opened dates
relative to today, so "overdue" and "due this week" stay true on demo day.

Reads KA_SERVICENOW_URL / _USER / _PASSWORD from the environment (source .env).
"""
import base64
import datetime as dt
import json
import os
import sys
import urllib.parse
import urllib.request

TABLE = "u_vulnerable_item"
COLUMNS = [  # element, label, max_length
    ("u_cve", "CVE", 40),
    ("u_risk_rating", "Risk rating", 20),
    ("u_cvss", "CVSS score", 10),
    ("u_asset", "Affected asset", 120),
    ("u_component", "Vulnerable component", 120),
    ("u_fixed_in", "Fixed in", 60),
    ("u_source", "Scanner", 40),
]
GROUPS = {"coupa": "Coupa AWS Middleware", "star": "Star Reporting", "hr": "HR WorkDay"}

# team, cve, rating, cvss, asset, component, fixed_in, scanner, state, opened_days_ago, due_in_days, description
VULNS = [
    ("coupa", "CVE-2021-44228", "Critical", "10.0", "pir-payment-router (Lambda)", "log4j-core 2.14.1", "2.17.1", "Snyk", "Work in Progress", 12, -2, "Log4Shell remote code execution via JNDI lookup in log4j-core"),
    ("coupa", "CVE-2022-42889", "Critical", "9.8", "po-flip-service (ECS)", "commons-text 1.9", "1.10.0", "Snyk", "Open", 3, 4, "Text4Shell: unsafe string interpolation in Apache Commons Text"),
    ("coupa", "CVE-2024-45337", "Critical", "9.1", "servicenow-sync (Lambda)", "golang.org/x/crypto 0.27.0", "0.31.0", "Snyk", "Open", 1, 6, "SSH public key authorization bypass in golang.org/x/crypto"),
    ("coupa", "CVE-2023-44487", "High", "7.5", "punchout-catalog-gateway (ALB/EC2)", "netty-codec-http2 4.1.94", "4.1.100.Final", "AWS Inspector", "Open", 20, -5, "HTTP/2 Rapid Reset denial of service"),
    ("coupa", "CVE-2020-8203", "High", "7.4", "invoice-ocr-intake (Lambda)", "lodash 4.17.15", "4.17.19", "Snyk", "Open", 9, 21, "Prototype pollution in lodash zipObjectDeep"),
    ("coupa", "CVE-2023-2650", "Medium", "6.5", "coupa-middleware base AMI", "openssl 3.0.8", "3.0.9", "Qualys", "Open", 30, 45, "OpenSSL OBJ_obj2txt excessive processing (DoS)"),
    ("coupa", "CVE-2022-22965", "Critical", "9.8", "po-change-order-service (ECS)", "spring-beans 5.3.17", "5.3.18", "Snyk", "Closed Complete", 60, -40, "Spring4Shell remote code execution via data binding"),
    ("star", "CVE-2022-1471", "Critical", "9.8", "data-call-pipeline (EMR)", "snakeyaml 1.33", "2.0", "Snyk", "Open", 5, 2, "SnakeYAML Constructor deserialization leads to remote code execution"),
    ("star", "CVE-2024-47561", "Critical", "9.3", "data-call-pipeline (EMR)", "avro 1.11.3", "1.11.4", "Snyk", "Work in Progress", 15, -1, "Apache Avro schema parsing allows arbitrary code execution"),
    ("star", "CVE-2023-38545", "High", "8.8", "data-call-submission-portal (EC2)", "curl 8.1.2", "8.4.0", "Qualys", "Open", 25, -8, "curl SOCKS5 heap buffer overflow"),
    ("star", "CVE-2023-20863", "Medium", "6.5", "star-mcas-reporting (ECS)", "spring-expression 5.3.26", "5.3.27", "Snyk", "Open", 7, 30, "Spring Expression Language denial of service"),
    ("star", "CVE-2024-21626", "High", "8.6", "star-batch EKS nodes", "runc 1.1.11", "1.1.12", "Wiz", "Pending", 18, 10, "Leaky Vessels container escape in runc"),
    ("hr", "CVE-2024-24790", "Critical", "9.8", "workday-adp-tax-integration (Lambda)", "go stdlib 1.22.2", "1.22.4", "Snyk", "Open", 2, 5, "net/netip mis-classifies IPv4-mapped IPv6 addresses"),
    ("hr", "CVE-2021-23337", "High", "7.2", "workday-coupa-employee-integration (Lambda)", "lodash 4.17.20", "4.17.21", "Snyk", "Open", 11, -3, "Command injection via lodash template"),
    ("hr", "CVE-2023-39325", "High", "7.5", "workday-payroll-integration (ECS)", "go stdlib 1.21.1", "1.21.3", "AWS Inspector", "Work in Progress", 16, 3, "net/http HTTP/2 rapid stream resets cause excessive work"),
    ("hr", "CVE-2023-45853", "Critical", "9.8", "workday-integrations base image", "zlib 1.2.13", "1.3.1", "Wiz", "Open", 4, 12, "MiniZip integer overflow and heap buffer overflow in zlib"),
    ("hr", "CVE-2022-25883", "Medium", "5.3", "workday-org-chart-viewer (S3/CloudFront build)", "semver 7.5.1", "7.5.2", "Snyk", "Open", 40, 60, "Regular expression denial of service in semver"),
    ("hr", "CVE-2024-3094", "Critical", "10.0", "workday-sftp-relay (EC2)", "xz-utils 5.6.0", "5.4.6", "Qualys", "Closed Complete", 90, -60, "xz/liblzma backdoor in sshd"),
]

BASE = os.environ["KA_SERVICENOW_URL"].rstrip("/") + "/api/now/table/"
AUTH = "Basic " + base64.b64encode(f"{os.environ['KA_SERVICENOW_USER']}:{os.environ['KA_SERVICENOW_PASSWORD']}".encode()).decode()


def call(method, path, body=None, **params):
    url = BASE + path + ("?" + urllib.parse.urlencode(params) if params else "")
    req = urllib.request.Request(url, method=method, data=json.dumps(body).encode() if body else None,
                                 headers={"Authorization": AUTH, "Accept": "application/json", "Content-Type": "application/json"})
    with urllib.request.urlopen(req) as r:
        raw = r.read()
    return json.loads(raw)["result"] if raw else None


def ensure_table():
    if call("GET", "sys_db_object", sysparm_query=f"name={TABLE}", sysparm_fields="sys_id"):
        return
    task = call("GET", "sys_db_object", sysparm_query="name=task", sysparm_fields="sys_id")[0]["sys_id"]
    call("POST", "sys_db_object", {"name": TABLE, "label": "Vulnerable Item", "super_class": task, "is_extendable": "true"})
    print("created table", TABLE)


def ensure_columns():
    have = {r["element"] for r in call("GET", "sys_dictionary", sysparm_query=f"name={TABLE}", sysparm_fields="element")}
    for el, label, n in COLUMNS:
        if el not in have:
            call("POST", "sys_dictionary", {"name": TABLE, "element": el, "column_label": label, "internal_type": "string", "max_length": str(n)})
            print("added column", el)
    if not call("GET", "sys_number", sysparm_query=f"category={TABLE}", sysparm_fields="sys_id"):
        call("POST", "sys_number", {"category": TABLE, "prefix": "VIT", "number": "1001000", "maximum_digits": "7"})


FORM = ["number", "short_description", "u_cve", "u_risk_rating", "u_cvss", "state", "assignment_group",
        "u_asset", "u_component", "u_fixed_in", "u_source", "opened_at", "due_date"]


def ensure_form():
    # Without its own section the table inherits task's form, which hides
    # every u_ column, so the VIT link the assistant gives would show no CVE.
    if call("GET", "sys_ui_section", sysparm_query=f"name={TABLE}", sysparm_fields="sys_id"):
        return
    view = call("GET", "sys_ui_view", sysparm_query="name=NULL", sysparm_fields="sys_id")[0]["sys_id"]
    sec = call("POST", "sys_ui_section", {"name": TABLE, "view": view, "caption": ""})["sys_id"]
    for i, el in enumerate(FORM):
        call("POST", "sys_ui_element", {"sys_ui_section": sec, "element": el, "position": str(i)})
    print("created form layout")


def reload_records():
    for r in call("GET", TABLE, sysparm_fields="sys_id", sysparm_limit="1000"):
        call("DELETE", f"{TABLE}/{r['sys_id']}")
    now = dt.datetime.now(dt.timezone.utc).replace(microsecond=0)
    fmt = "%Y-%m-%d %H:%M:%S"
    for team, cve, rating, cvss, asset, comp, fixed, src, state, opened_ago, due_in, desc in VULNS:
        rec = {
            "short_description": f"{cve} {desc}",
            "assignment_group": GROUPS[team],
            "state": state,
            "active": "false" if state.startswith("Closed") else "true",
            "opened_at": (now - dt.timedelta(days=opened_ago)).strftime(fmt),
            "due_date": (now + dt.timedelta(days=due_in)).strftime(fmt),
            "u_cve": cve, "u_risk_rating": rating, "u_cvss": cvss, "u_asset": asset,
            "u_component": comp, "u_fixed_in": fixed, "u_source": src,
        }
        # Display values so the group matches by name and state by label;
        # dates are then read in the integration user's timezone, which is
        # fine at day granularity.
        out = call("POST", TABLE, rec, sysparm_input_display_value="true", sysparm_fields="number")
        print(out["number"], team, cve, rating, state)


if __name__ == "__main__":
    ensure_table()
    ensure_columns()
    ensure_form()
    reload_records()
    sys.exit(0)
