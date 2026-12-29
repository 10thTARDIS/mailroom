// SPDX-License-Identifier: AGPL-3.0-only

package ml

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func TestASignInCodeHasALeastScore(t *testing.T) {
	user := ulid.Make()
	s := NewScorer(nil)
	s.cache[user] = cachedModel{model: coldStartModel{}, loadedAt: time.Now()}
	// The worst mail the cold start knows.
	facts := MessageFacts{SenderAddress: "no-reply@news.example", IsListMail: true, HasListUnsubscribe: true, InboundCount: 40}
	score := func(f MessageFacts) (float64, []FeatureContribution) {
		t.Helper()
		got, _, top, err := s.ScoreMessage(context.Background(), user, f)
		if err != nil {
			t.Fatal(err)
		}
		var why []FeatureContribution
		if err := json.Unmarshal(top, &why); err != nil {
			t.Fatal(err)
		}
		return got, why
	}
	if got, _ := score(facts); got >= PriorityGateThreshold {
		t.Fatalf("the control is important already: %v", got)
	}
	facts.SignInCode = true
	got, why := score(facts)
	if got != signInScore || len(why) == 0 || len(why) > topFeaturesN || why[0].Key != signInKey {
		t.Errorf("score %v, because of %+v", got, why)
	}
	if FeatureLabel(signInKey) == signInKey {
		t.Error("the reason has no words")
	}
	if _, ok := featuresFromFacts(facts)[signInKey]; ok {
		t.Error("a model would learn from its own floor")
	}
}
