package orgreports

import (
	"context"
	"fmt"
)

// OrgWallet is the complete discovery-safe wallet shape returned by the org
// command. Address and Addresses are both retained because legacy watch
// wallets and modern account-based wallets expose different fields.
type OrgWallet struct {
	ID                      string         `json:"id"`
	Name                    string         `json:"name"`
	Description             string         `json:"description,omitempty"`
	Type                    int            `json:"type,omitempty"`
	NetworkID               string         `json:"networkId,omitempty"`
	Address                 string         `json:"address,omitempty"`
	Addresses               []string       `json:"addresses,omitempty"`
	SubsidiaryID            string         `json:"subsidiaryId,omitempty"`
	IsBalanceMonitoringOnly bool           `json:"isBalanceMonitoringOnly,omitempty"`
	Metadata                map[string]any `json:"metadata,omitempty"`
}

type WalletPermission struct {
	UserID string `json:"userId"`
	Role   int    `json:"role"`
}

func (c *Client) OrgWallets(ctx context.Context, orgID string) ([]OrgWallet, error) {
	var response struct {
		Wallets []OrgWallet `json:"wallets"`
	}
	if err := c.postCommand(ctx, orgID, "cli-org-wallets-query", map[string]any{}, &response); err != nil {
		return nil, err
	}
	return response.Wallets, nil
}

func (c *Client) CreateOrgWallet(ctx context.Context, orgID string, wallet map[string]any, permissions []WalletPermission) (*OrgWallet, error) {
	if permissions == nil {
		// The command requires prems as a non-null list. A nil Go slice would encode
		// as null and fail validation before execution; an empty list is valid.
		permissions = []WalletPermission{}
	}
	var response struct {
		Wallet *OrgWallet `json:"createWallet"`
	}
	input := map[string]any{"wallet": wallet, "prems": permissions}
	if err := c.postCommand(ctx, orgID, "cli-create-org-wallet-mutation", input, &response); err != nil {
		return nil, err
	}
	if response.Wallet == nil || response.Wallet.ID == "" {
		return nil, fmt.Errorf("create wallet response did not include a wallet id")
	}
	return response.Wallet, nil
}
