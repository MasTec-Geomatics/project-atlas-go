package identity

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"sync"
	"time"
)

const (
	keyRefresh  = 30 * time.Second
	keyLifetime = 2 * time.Minute
)

type cachedKey struct {
	key     *rsa.PublicKey
	expires time.Time
}

type clerkKeys struct {
	path              string
	mu                sync.Mutex
	nextRead          time.Time
	current, previous cachedKey
	unavailable       bool
}

// Keep one predecessor during rollover. Neither a read error nor a rotation
// extends the lifetime of a previously read key.
func (k *clerkKeys) trusted() ([2]*rsa.PublicKey, bool) {
	if k.path == "" {
		return [2]*rsa.PublicKey{k.current.key}, k.current.key == nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if !now.Before(k.nextRead) {
		key := readClerkKey(k.path)
		k.nextRead = now.Add(keyRefresh)
		k.unavailable = key == nil
		if key != nil {
			if k.current.key != nil && !key.Equal(k.current.key) {
				k.previous = k.current
			}
			k.current = cachedKey{key: key, expires: now.Add(keyLifetime)}
		}
	}
	now = time.Now()
	var keys [2]*rsa.PublicKey
	for i, candidate := range [...]cachedKey{k.current, k.previous} {
		if now.Before(candidate.expires) {
			keys[i] = candidate.key
		}
	}
	return keys, k.unavailable
}

func readClerkKey(path string) *rsa.PublicKey {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	const limit = 16384
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil
	}
	return parseClerkKey(data)
}

func parseClerkKey(data []byte) *rsa.PublicKey {
	// Accept exactly one PKIX public key, never silently pin the first key
	// of a bundle that includes a replacement.
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	public, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil
	}
	key, ok := public.(*rsa.PublicKey)
	if !ok || key.N.BitLen() < 2048 {
		return nil
	}
	return key
}
