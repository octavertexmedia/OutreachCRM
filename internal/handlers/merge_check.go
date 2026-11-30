package handlers

import (
	"strings"

	"github.com/manishkumar/outreachcrm/internal/models"
	"github.com/manishkumar/outreachcrm/internal/writing"
)

// mergeIssue is one lead whose data cannot fill a step's merge fields.
type mergeIssue struct {
	Lead   models.Lead
	Step   int
	Fields string
}

// mergeCheckLimit bounds how many enrolled leads the panel inspects.
const mergeCheckLimit = 2000

// campaignMergeIssues lists enrolled leads missing a field any step uses
// (variant B included when A/B is on). The sequencer would dead-letter these.
func campaignMergeIssues(camp models.Campaign, steps []models.SequenceStep, leads []models.Lead) []mergeIssue {
	var out []mergeIssue
	for _, l := range leads {
		for _, st := range steps {
			missing := writing.MissingMergeFields(st.SubjectTemplate, st.BodySpintax, l)
			if camp.ABEnabled && (st.VariantBSubject != "" || st.VariantBBody != "") {
				missing = append(missing, writing.MissingMergeFields(st.VariantBSubject, st.VariantBBody, l)...)
			}
			if len(missing) > 0 {
				out = append(out, mergeIssue{Lead: l, Step: st.StepOrder, Fields: strings.Join(dedupe(missing), ", ")})
			}
		}
	}
	return out
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
