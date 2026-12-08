package orgreports

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// orgAssetsPageSize and orgAssetsMaxPages bound the asset-svc read: 50 pages of
// 1000 covers any organization asset-svc will list unpaginated (10000) five
// times over, and the cap stops a server that keeps returning a cursor.
const (
	orgAssetsPageSize = 1000
	orgAssetsMaxPages = 50
)

// OrgAssetSpamOverride is one coin the organization has explicitly marked spam
// or not spam in asset-svc (Org_Asset_Overrides). The org's decision wins over
// the global address-svc spam score.
type OrgAssetSpamOverride struct {
	AssetID string
	IsSpam  bool
}

// OrgAssetSpamOverrides lists the organization's explicit spam decisions,
// keyed by asset id ("COIN.1005"). Assets the org has not overridden are
// absent. It reads asset-svc through the gateway route
// /v3/orgs/{orgId}/assets, following nextPageToken.
func (c *Client) OrgAssetSpamOverrides(ctx context.Context, orgID string) (map[string]OrgAssetSpamOverride, error) {
	overrides := map[string]OrgAssetSpamOverride{}
	pageToken := ""
	for page := 0; page < orgAssetsMaxPages; page++ {
		query := url.Values{"pageSize": []string{fmt.Sprint(orgAssetsPageSize)}}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		path := "/v3/orgs/" + url.PathEscape(orgID) + "/assets?" + query.Encode()
		data, err := c.RawRequest(ctx, APIServiceCore, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		var response struct {
			Assets []struct {
				AssetID        string `json:"assetId"`
				IsSpamOverride *bool  `json:"isSpamOverride"`
			} `json:"assets"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(data, &response); err != nil {
			return nil, fmt.Errorf("decode organization assets: %w", err)
		}
		for _, asset := range response.Assets {
			if asset.IsSpamOverride != nil && asset.AssetID != "" {
				overrides[asset.AssetID] = OrgAssetSpamOverride{AssetID: asset.AssetID, IsSpam: *asset.IsSpamOverride}
			}
		}
		if response.NextPageToken == "" {
			return overrides, nil
		}
		pageToken = response.NextPageToken
	}
	return nil, fmt.Errorf("organization assets did not finish within %d pages of %d", orgAssetsMaxPages, orgAssetsPageSize)
}
