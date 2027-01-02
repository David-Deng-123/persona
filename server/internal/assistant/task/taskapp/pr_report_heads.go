package taskapp

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ReportPRHeadOIDs collects valid 40-character hex head_oid values keyed by
// normalized PR URL across every criterion of one report_to_supervisor call.
// A brand-new PR is often attached to several criteria in the same report;
// supplying the head once must satisfy the sibling pr artifacts instead of
// rejecting the whole report as unobserved.
func ReportPRHeadOIDs(reports []assistantwire.CriterionReport) map[string]string {
	heads := make(map[string]string)
	for _, report := range reports {
		for _, artifact := range report.Artifacts {
			if artifact.Kind != assistantwire.CriterionArtifactKindPr || !assistantwire.ValidHeadOID(artifact.HeadOid) {
				continue
			}
			key := NormalizePRURL(artifact.URL)
			if key == "" {
				continue
			}
			if _, ok := heads[key]; !ok {
				heads[key] = strings.ToLower(artifact.HeadOid)
			}
		}
	}
	return heads
}

// PRHeadWithReport falls back from the hub-observed head to a head supplied
// on a sibling pr artifact for the same URL in the same report.
func PRHeadWithReport(observed string, reportHeads map[string]string, rawURL string) string {
	if observed != "" {
		return observed
	}
	if reportHeads != nil {
		return reportHeads[NormalizePRURL(rawURL)]
	}
	return ""
}
