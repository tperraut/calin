package core

import (
	"calin/internal/secret"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

type AgentRef struct{ SessionID, AgentID string }
type Tokens struct {
	mu     sync.Mutex
	agents map[[32]byte]AgentRef
}
type Token struct {
	value  secret.Secret
	tokens *Tokens
}

func (t Token) Value() secret.Secret { return t.value }
func (t Token) Revoke() {
	t.tokens.mu.Lock()
	defer t.tokens.mu.Unlock()
	delete(t.tokens.agents, sha256.Sum256([]byte(t.value.Reveal())))
}

// Issue returns a token for one agent start. Its owner must defer token.Revoke().
func (t *Tokens) Issue(agent AgentRef) Token {
	var bytes [32]byte
	rand.Read(bytes[:])
	value := hex.EncodeToString(bytes[:])
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.agents == nil {
		t.agents = make(map[[32]byte]AgentRef)
	}
	t.agents[sha256.Sum256([]byte(value))] = agent
	return Token{secret.New(value), t}
}
func (t *Tokens) Agent(value secret.Secret) (AgentRef, bool) {
	key := sha256.Sum256([]byte(value.Reveal()))
	t.mu.Lock()
	defer t.mu.Unlock()
	a, ok := t.agents[key]
	return a, ok
}
func (t *Tokens) IsLive(agent AgentRef) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, a := range t.agents {
		if a == agent {
			return true
		}
	}
	return false
}
