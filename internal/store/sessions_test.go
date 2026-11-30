package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/brianuuuu/xinghe/internal/domain"
	"os"
	"testing"
	"time"
)

func TestAdminSessionHashStorageAndRevocation(t *testing.T) {
	dir, e := os.MkdirTemp("", "xinghe-p06-session-")
	if e != nil {
		t.Fatal(e)
	}
	t.Log("retained database:", dir)
	b := bootTest(t, dir)
	ctx := context.Background()
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	now := time.Now().UTC()
	s := AdminSession{ID: "S-test", PrincipalID: "admin", TokenHash: hash("token"), CSRFHash: hash("csrf"), CreatedAt: now, ExpiresAt: now.Add(time.Hour), ServiceGeneration: b.ServiceGeneration}
	if e = b.DB.CreateAdminSession(ctx, s); e != nil {
		t.Fatal(e)
	}
	var token, csrf string
	if e = b.DB.read.QueryRow("SELECT token_hash,csrf_hash FROM admin_sessions WHERE id=?", s.ID).Scan(&token, &csrf); e != nil || token != s.TokenHash || csrf != s.CSRFHash {
		t.Fatal("stored plaintext", e)
	}
	if _, e = b.DB.VerifyAdminSession(ctx, token, now); e != nil {
		t.Fatal(e)
	}
	if _, e = b.DB.VerifyAdminSession(ctx, token, s.ExpiresAt); e == nil {
		t.Fatal("expiry boundary allowed")
	}
	if _, e = b.DB.RevokeAdminSession(ctx, s.ID, now); e != nil {
		t.Fatal(e)
	}
	var count int
	var revoked string
	if e = b.DB.read.QueryRow("SELECT count(*),revoked_at FROM admin_sessions WHERE id=?", s.ID).Scan(&count, &revoked); e != nil || count != 1 || revoked == "" {
		t.Fatal("revocation must retain row", e)
	}
	if _, e = b.DB.VerifyAdminSession(ctx, token, now); e == nil {
		t.Fatal("revoked session accepted")
	}
	s.ID = domain.SessionID("bad")
	s.TokenHash = "plaintext"
	if e = b.DB.CreateAdminSession(ctx, s); e == nil {
		t.Fatal("plaintext accepted")
	}
}
