package vault_plugin_secrets_grafana

import (
	"context"
	"errors"
	"fmt"

	"github.com/Boostport/vault-plugin-secrets-grafana/client"
	"github.com/hashicorp/vault/sdk/framework"
	"github.com/hashicorp/vault/sdk/logical"
)

func pathConfigRotate(b *grafanaBackend) *framework.Path {
	return &framework.Path{
		Pattern: "config/rotate",
		Fields: map[string]*framework.FieldSchema{
			"token_name": {
				Type:        framework.TypeString,
				Description: "Optional. Name for the new service account token.",
			},
		},
		Operations: map[logical.Operation]framework.OperationHandler{
			logical.UpdateOperation: &framework.PathOperation{
				Callback: b.pathConfigRotateWrite,
				Summary:  "Rotate the Grafana service account token.",
			},
		},
		HelpSynopsis:    `Rotate the Grafana service account token.`,
		HelpDescription: `This will rotate the service account token used to access Grafana from this plugin. A new token is created for the same service account, and the old token is automatically revoked (on subsequent rotations after the first). Only works for standalone Grafana instances (type=grafana).`,
	}
}

func (b *grafanaBackend) pathConfigRotateWrite(ctx context.Context, req *logical.Request, data *framework.FieldData) (*logical.Response, error) {
	b.lock.Lock()
	defer b.lock.Unlock()

	// Get current configuration
	config, err := getConfig(ctx, req.Storage)
	if err != nil {
		return nil, fmt.Errorf("error reading configuration: %w", err)
	}

	if config == nil {
		return logical.ErrorResponse("backend not configured"), nil
	}

	if config.Token == "" {
		return logical.ErrorResponse("missing token in configuration"), errors.New("missing token")
	}

	// Only support rotation for standalone Grafana instances
	if config.Type != GrafanaType {
		return logical.ErrorResponse("rotation only supported for standalone Grafana instances (type=grafana)"),
			errors.New("rotation not supported for type: " + config.Type)
	}

	// Create client with current token to introspect
	grafanaClient, err := client.New(config.URL, config.Token)
	if err != nil {
		return nil, fmt.Errorf("error creating grafana client: %w", err)
	}

	// Get current service account information
	currentUser, err := grafanaClient.GetCurrentUser()
	if err != nil {
		return logical.ErrorResponse("error getting current service account information: %s", err.Error()), err
	}

	// Verify this is a service account
	if !currentUser.IsServiceAccount {
		return logical.ErrorResponse("current token does not belong to a service account"),
			errors.New("token is not a service account token")
	}

	serviceAccountID := currentUser.ID

	// Store old token info for later revocation
	oldTokenID := config.TokenID
	oldServiceAccountID := config.ServiceAccountID

	// Determine token name
	tokenName := "vault-rotated-token"
	if val, ok := data.GetOk("token_name"); ok {
		tokenName = val.(string)
	}

	// Create new token for the same service account (using the OLD token)
	newTokenInput := client.CreateServiceAccountTokenInput{
		Name:             tokenName,
		ServiceAccountID: serviceAccountID,
	}

	newToken, err := grafanaClient.CreateServiceAccountToken(newTokenInput)
	if err != nil {
		return logical.ErrorResponse("error creating new service account token: %s", err.Error()), err
	}

	// Update configuration with new token and metadata
	config.Token = newToken.Key
	config.ServiceAccountID = serviceAccountID
	config.TokenID = newToken.ID

	// Save updated configuration
	entry, err := logical.StorageEntryJSON(configStoragePath, config)
	if err != nil {
		return nil, fmt.Errorf("error encoding configuration: %w", err)
	}

	err = req.Storage.Put(ctx, entry)
	if err != nil {
		return nil, fmt.Errorf("error saving configuration: %w", err)
	}

	// Reset client so next invocation picks up new token
	b.reset()

	// Now revoke the old token using a client with the NEW token
	var revokedOldToken bool
	if oldTokenID != 0 && oldServiceAccountID == serviceAccountID {
		// Create a new client with the new token
		newClient, err := client.New(config.URL, newToken.Key)
		if err != nil {
			b.Logger().Warn("failed to create client for token revocation", "error", err)
		} else {
			err = newClient.DeleteServiceAccountToken(oldServiceAccountID, oldTokenID)
			if err != nil {
				b.Logger().Warn("failed to revoke old token during rotation", "error", err, "token_id", oldTokenID)
				// Don't fail the rotation if we can't revoke the old token
			} else {
				revokedOldToken = true
				b.Logger().Info("revoked old token during rotation", "token_id", oldTokenID)
			}
		}
	}

	responseData := map[string]interface{}{
		"service_account_id":    serviceAccountID,
		"service_account_login": currentUser.Login,
		"new_token_name":        newToken.Name,
		"new_token_id":          newToken.ID,
	}

	if revokedOldToken {
		responseData["message"] = "Token rotated successfully. Old token was revoked."
	} else if oldTokenID != 0 {
		responseData["message"] = "Token rotated successfully. Warning: Failed to revoke old token."
	} else {
		responseData["message"] = "Token rotated successfully. Note: Old token was not revoked (no token ID stored from previous rotation)."
	}

	return &logical.Response{
		Data: responseData,
	}, nil
}
