package web

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/tboock/hvv-anzeiger-go/internal/config"
)

const (
	// maxPlans is the number of previews that may wait for a decision.
	maxPlans = 20
	// planLifetime is how long a preview may be applied.
	planLifetime = 10 * time.Minute
)

// A plan is a previewed change that waits for confirmation.
type plan struct {
	expires   time.Time
	candidate *config.Config
	// baseRevision is the revision of the active file the preview showed.
	baseRevision string
}

// A planStore keeps previewed changes in memory until they are applied,
// cancelled or expired. A restart discards them, which only costs the user a
// new preview. It is safe for concurrent use.
type planStore struct {
	mu    sync.Mutex
	plans map[string]plan
}

func newPlanStore() *planStore {
	return &planStore{plans: make(map[string]plan)}
}

// add keeps a previewed candidate and returns the token that redeems it. It
// reports false if too many previews are open.
func (p *planStore) add(candidate *config.Config, baseRevision string) (token string, ok bool) {
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, kept := range p.plans {
		if !kept.expires.After(now) {
			delete(p.plans, key)
		}
	}
	if len(p.plans) >= maxPlans {
		return "", false
	}
	raw := make([]byte, 32)
	rand.Read(raw) // never fails, see crypto/rand
	token = hex.EncodeToString(raw)
	p.plans[token] = plan{expires: now.Add(planLifetime), candidate: candidate, baseRevision: baseRevision}
	return token, true
}

// take removes the plan for token and returns it. It reports false if the
// token is unknown, was used before or has expired.
func (p *planStore) take(token string) (plan, bool) {
	p.mu.Lock()
	kept, found := p.plans[token]
	delete(p.plans, token)
	p.mu.Unlock()
	if !found || !kept.expires.After(time.Now()) {
		return plan{}, false
	}
	return kept, true
}

// drop forgets the plan for token, if there is one.
func (p *planStore) drop(token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.plans, token)
}
