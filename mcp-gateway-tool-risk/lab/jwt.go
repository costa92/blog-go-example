package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"
)

// mintJWT 生成一把 ES256 密钥，写出 jwks.json 和 viewer/admin 两个令牌，给 agentgateway 的 jwtAuth 用。
// 私钥不落盘，令牌 1 小时后过期。
func mintJWT(dir string) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	pad := func(b []byte) []byte { return append(make([]byte, 32-len(b)), b...) }
	jwks := map[string]any{"keys": []any{map[string]any{
		"kty": "EC", "crv": "P-256", "kid": "lab", "alg": "ES256", "use": "sig",
		"x": b64(pad(key.X.Bytes())), "y": b64(pad(key.Y.Bytes())),
	}}}
	os.MkdirAll(dir, 0o755)
	write := func(name string, v []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), v, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	j, _ := json.Marshal(jwks)
	write("jwks.json", j)
	for _, role := range []string{"viewer", "admin"} {
		h, _ := json.Marshal(map[string]any{"alg": "ES256", "typ": "JWT", "kid": "lab"})
		c, _ := json.Marshal(map[string]any{"iss": "lab", "aud": "lab-mcp", "sub": role + "-user", "role": role,
			"exp": time.Now().Add(time.Hour).Unix()})
		signing := b64(h) + "." + b64(c)
		sum := sha256.Sum256([]byte(signing))
		r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
		if err != nil {
			log.Fatal(err)
		}
		write(role+".jwt", []byte(signing+"."+b64(append(pad(r.Bytes()), pad(s.Bytes())...))))
	}
	log.Printf("wrote jwks.json, viewer.jwt, admin.jwt to %s", dir)
}
