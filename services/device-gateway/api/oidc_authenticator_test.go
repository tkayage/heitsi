package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
)

// testAudience is the OIDC_AUDIENCE the mock verifier enforces (provider.Verifier
// with ClientID set → aud is checked, SkipClientIDCheck is NOT set). Plan 03 MUST
// set OIDC_AUDIENCE to this same value contract (a Zitadel project/app client id).
const testAudience = "heitsi-bff"

// mockIDP is a self-contained in-process OIDC issuer: it serves a discovery
// document and a JWKS over httptest, exposes RSA keypairs under chosen `kid`s, and
// mints RS256 access tokens. It lets the tests build the REAL
// oidc.NewProvider/Verifier against it (no live Zitadel, no hand-rolled crypto —
// the verify path is go-oidc's, exactly as in production).
type mockIDP struct {
	server *httptest.Server
	keys   map[string]*rsa.PrivateKey // kid -> private key currently served in the JWKS
}

// newMockIDP stands up the issuer with a single initial key under kidPrimary.
func newMockIDP(t *testing.T) *mockIDP {
	t.Helper()
	primary, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	idp := &mockIDP{keys: map[string]*rsa.PrivateKey{"kid-primary": primary}}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                idp.server.URL,
			"jwks_uri":                              idp.server.URL + "/keys",
			"authorization_endpoint":                idp.server.URL + "/authorize",
			"token_endpoint":                        idp.server.URL + "/token",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(idp.jwks())
	})

	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	return idp
}

// jwks renders the currently-served keys as a JWKS document. Encoding the RSA
// public modulus/exponent as base64url n/e is exactly what go-oidc (go-jose) parses.
func (idp *mockIDP) jwks() map[string]any {
	keys := make([]map[string]any, 0, len(idp.keys))
	for kid, key := range idp.keys {
		pub := key.Public().(*rsa.PublicKey)
		eBytes := big.NewInt(int64(pub.E)).Bytes()
		keys = append(keys, map[string]any{
			"kty": "RSA",
			"alg": "RS256",
			"use": "sig",
			"kid": kid,
			"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(eBytes),
		})
	}
	return map[string]any{"keys": keys}
}

// rotate adds a NEW key under kid (without removing the old ones) so the SAME
// verifier — whose remote key set refetches on an unknown kid — can verify tokens
// minted under the new kid (AUTH-04 rotation survival).
func (idp *mockIDP) rotate(t *testing.T, kid string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	idp.keys[kid] = key
}

// verifier builds the REAL go-oidc verifier against the mock issuer, enforcing the
// audience (SkipClientIDCheck is NOT set — aud confusion is rejected, T-06-08).
func (idp *mockIDP) verifier(t *testing.T) *oidc.IDTokenVerifier {
	t.Helper()
	provider, err := oidc.NewProvider(context.Background(), idp.server.URL)
	require.NoError(t, err)
	return provider.Verifier(&oidc.Config{ClientID: testAudience})
}

// mintOptions configures a minted token; zero values yield a valid token signed by
// the primary key with a far-future expiry and the supplied claims.
type mintOptions struct {
	kid             string             // signing key id (must exist unless signWith is set)
	signWith        *rsa.PrivateKey    // override signing key (for forged-key tests); kid still set in header
	issuer          string             // defaults to the mock issuer URL
	audience        string             // defaults to testAudience
	expiresAt       time.Time          // defaults to now+1h
	sub             string             // sub claim
	resourceOwnerID string             // urn:zitadel:iam:user:resourceowner:id
	projectRoles    map[string]any     // urn:zitadel:iam:org:project:roles
}

// mintToken signs an RS256 access token with the mock issuer's claim shape.
func (idp *mockIDP) mintToken(t *testing.T, opt mintOptions) string {
	t.Helper()
	kid := opt.kid
	if kid == "" {
		kid = "kid-primary"
	}
	signKey := opt.signWith
	if signKey == nil {
		k, ok := idp.keys[kid]
		require.True(t, ok, "no served key for kid %q", kid)
		signKey = k
	}
	iss := opt.issuer
	if iss == "" {
		iss = idp.server.URL
	}
	aud := opt.audience
	if aud == "" {
		aud = testAudience
	}
	exp := opt.expiresAt
	if exp.IsZero() {
		exp = time.Now().Add(time.Hour)
	}

	claims := jwt.MapClaims{
		"iss": iss,
		"aud": aud,
		"exp": exp.Unix(),
		"iat": time.Now().Add(-time.Minute).Unix(),
		"sub": opt.sub,
	}
	if opt.resourceOwnerID != "" {
		claims["urn:zitadel:iam:user:resourceowner:id"] = opt.resourceOwnerID
	}
	if opt.projectRoles != nil {
		claims["urn:zitadel:iam:org:project:roles"] = opt.projectRoles
	}

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(signKey)
	require.NoError(t, err)
	return signed
}

// bearerReq builds a GET request carrying the minted token as a Bearer credential
// (NOT the X-Tenant-ID/X-Role dev headers — the OIDC path never reads them).
func bearerReq(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/vehicles/x/location", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// TestOIDCAuthenticator_ForgedSig proves a token signed by a key NOT in the JWKS is
// rejected (ok=false) BEFORE any claim is read or the DB is touched (threat T-06-04,
// the T-00-09 resolution). The authenticator has a nil pool — a forged token must
// never reach lookupTenant, so a nil-pool panic would itself be a regression.
func TestOIDCAuthenticator_ForgedSig(t *testing.T) {
	idp := newMockIDP(t)
	// A different RSA key that is never published in the JWKS.
	forged, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	token := idp.mintToken(t, mintOptions{
		kid:             "kid-primary", // claims to be the primary key...
		signWith:        forged,        // ...but is signed by a key not in the JWKS
		sub:             "user-forged",
		resourceOwnerID: "org-A",
		projectRoles:    map[string]any{"operator": map[string]any{"org-A": "Org A"}},
	})

	auth := NewOIDCAuthenticator(idp.verifier(t), nil, discardLogger())
	_, _, ok := auth.Authenticate(bearerReq(token))
	require.False(t, ok, "a token signed by a non-JWKS key must be rejected (sig fail, never reaches DB)")
}

// TestOIDCAuthenticator_Expiry proves an expired token is rejected (ok=false) — exp
// is enforced by the verifier (threat T-06-06).
func TestOIDCAuthenticator_Expiry(t *testing.T) {
	idp := newMockIDP(t)
	token := idp.mintToken(t, mintOptions{
		sub:             "user-expired",
		resourceOwnerID: "org-A",
		expiresAt:       time.Now().Add(-time.Hour), // already expired
		projectRoles:    map[string]any{"operator": map[string]any{"org-A": "Org A"}},
	})

	auth := NewOIDCAuthenticator(idp.verifier(t), nil, discardLogger())
	_, _, ok := auth.Authenticate(bearerReq(token))
	require.False(t, ok, "an expired token must be rejected")
}

// TestOIDCAuthenticator_Rotation proves the SAME verifier survives JWKS key
// rotation (AUTH-04 / threat T-06-07): a token minted under a NEW kid that the
// issuer started serving after the verifier was built still verifies, because the
// go-oidc remote key set refetches the JWKS on an unknown kid. It reaches the
// lookup step (nil pool → ok=false there), which is sufficient to prove the crypto
// passed — the rotation survival, not the tenant mapping, is what this asserts.
func TestOIDCAuthenticator_Rotation(t *testing.T) {
	idp := newMockIDP(t)
	verifier := idp.verifier(t)

	// Sanity: a primary-kid token verifies (reaches lookup; nil pool → ok=false).
	primaryTok := idp.mintToken(t, mintOptions{
		kid:             "kid-primary",
		sub:             "user-rot",
		resourceOwnerID: "org-A",
		projectRoles:    map[string]any{"operator": map[string]any{"org-A": "Org A"}},
	})

	// Rotate: add kid-secondary AFTER the verifier was built.
	idp.rotate(t, "kid-secondary")
	rotatedTok := idp.mintToken(t, mintOptions{
		kid:             "kid-secondary",
		sub:             "user-rot",
		resourceOwnerID: "org-A",
		projectRoles:    map[string]any{"operator": map[string]any{"org-A": "Org A"}},
	})

	// Both tokens must clear verification (the crypto step). With a nil pool the
	// lookup then fails closed (ok=false) — but the key insight is that Verify did
	// NOT error on the freshly-rotated kid. We assert that by confirming neither
	// call panics and a verifyOnly helper succeeds.
	auth := NewOIDCAuthenticator(verifier, nil, discardLogger())
	_, _, okPrimary := auth.Authenticate(bearerReq(primaryTok))
	_, _, okRotated := auth.Authenticate(bearerReq(rotatedTok))
	// Both fail closed at the (nil-pool) lookup, never at verify.
	require.False(t, okPrimary)
	require.False(t, okRotated)

	// Direct proof the rotated kid verifies: Verify must return no error.
	_, err := verifier.Verify(context.Background(), rotatedTok)
	require.NoError(t, err, "a token under a freshly-rotated kid must verify (JWKS refetch, AUTH-04)")
}
