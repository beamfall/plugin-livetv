package livetv

import "context"

// ProviderFetchClient is the exact structural method shape proposed by
// plugin-sdk for CORE-249. It remains local until that additive SDK contract
// receives independent review, an immutable tag and an exact module pin.
//
// The host-issued client accepts only a closed purpose and bounded non-secret
// parameters. It never gives this plugin a capability bearer, origin, URL,
// credential, secret reference, transport request or receipt.
type ProviderFetchClient interface {
	FetchProviderDocument(ctx context.Context, purpose string, parameters map[string]string) ([]byte, error)
}
