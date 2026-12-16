package rag

import "testing"

func TestLiveGates(t *testing.T) {
	cases := []struct {
		q            string
		vuln, commit bool
	}{
		{"What critical vulnerabilities are open for my team?", true, false},
		{"any vulns past due?", true, false},
		{"tell me about VIT1001003", true, false},
		{"how do I fix CVE-2021-44228", true, false},
		{"what was the last change committed to the repo?", false, true},
		{"show me recent commits", false, true},
		{"what changed in the repo this week", false, true},
		{"what is the GitLab repo link for Coupa?", false, false},
		{"where is the repository for the ADP integration", false, false},
		{"how does the PO flip service work", false, false},
	}
	for _, c := range cases {
		if got := isVulnQuery(c.q); got != c.vuln {
			t.Errorf("isVulnQuery(%q) = %v, want %v", c.q, got, c.vuln)
		}
		if got := isCommitQuery(c.q); got != c.commit {
			t.Errorf("isCommitQuery(%q) = %v, want %v", c.q, got, c.commit)
		}
	}
}
