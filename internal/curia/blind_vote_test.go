package curia

import (
	"testing"

	"github.com/liliang-cn/tagit/internal/artifacts"
)

func TestDetectTargetProposalMapsBlindAnonymousIDs(t *testing.T) {
	proposals := make([]proposalEnvelope, 10)
	for i := range proposals {
		proposals[i] = proposalEnvelope{
			proposal: artifacts.ProposalPayload{
				ProposalID: "prop_real_" + string(rune('a'+i)),
				Summary:    "summary",
			},
		}
	}
	_, byAnon := reviewPrompt(ExecuteRequest{BasePrompt: "test", NodeTitle: "node"}, proposals, proposals[0].author)

	if got := detectTargetProposal("I choose proposal_2 because it is cleaner.", proposals, byAnon, "fallback"); got != "prop_real_b" {
		t.Fatalf("proposal_2 mapped to %q, want prop_real_b", got)
	}
	if got := detectTargetProposal("Best option is PROPOSAL_10 (complete tests).", proposals, byAnon, "fallback"); got != "prop_real_j" {
		t.Fatalf("proposal_10 mapped to %q, want prop_real_j (must not match proposal_1)", got)
	}
	if got := detectTargetProposal("prop_real_c wins directly", proposals, byAnon, "fallback"); got != "prop_real_c" {
		t.Fatalf("direct ID mapped to %q, want prop_real_c", got)
	}
	if got := detectTargetProposal("no id mentioned", proposals, byAnon, "fallback"); got != "fallback" {
		t.Fatalf("no match mapped to %q, want fallback", got)
	}
}
