package vault_plugin_secrets_grafana

import (
	"context"
	"fmt"
	"time"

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
	b.Logger().Info("rotation: starting token rotation")

	// Get current configuration (without holding lock during HTTP calls)
	config, err := getConfig(ctx, req.Storage)
	if err != nil {
		b.Logger().Error("rotation: failed to get config", "error", err)
		return nil, fmt.Errorf("error reading configuration: %w", err)
	}

	if config == nil {
		b.Logger().Error("rotation: backend not configured")
		return logical.ErrorResponse("backend not configured"), nil
	}

	if config.Token == "" {
		b.Logger().Error("rotation: missing token in configuration")
		return logical.ErrorResponse("missing token in configuration"), nil
	}

	// Only support rotation for standalone Grafana instances
	if config.Type != GrafanaType {
		b.Logger().Error("rotation: wrong type", "type", config.Type)
		return logical.ErrorResponse("rotation only supported for standalone Grafana instances (type=grafana)"), nil
	}

	b.Logger().Info("rotation: configuration validated", "url", config.URL, "type", config.Type)

	// Store old token info for later revocation (before HTTP calls)
	oldTokenID := config.TokenID
	oldServiceAccountID := config.ServiceAccountID

	// Create client with current token to introspect (no lock needed for HTTP calls)
	b.Logger().Info("rotation: creating grafana client")
	grafanaClient, err := client.New(config.URL, config.Token)
	if err != nil {
		b.Logger().Error("rotation: failed to create client", "error", err)
		return nil, fmt.Errorf("error creating grafana client: %w", err)
	}

	// Get current service account information
	b.Logger().Info("rotation: getting current user information")
	currentUser, err := grafanaClient.GetCurrentUser()
	if err != nil {
		b.Logger().Error("rotation: failed to get current user", "error", err)
		return logical.ErrorResponse("error getting current service account information: %s", err.Error()), nil
	}

	b.Logger().Info("rotation: got current user", "name", currentUser.Name, "uid", currentUser.UID, "login", currentUser.Login)

	// Verify this is a service account
	if !currentUser.IsServiceAccount() {
		b.Logger().Error("rotation: not a service account", "uid", currentUser.UID)
		return logical.ErrorResponse("current token does not belong to a service account"), nil
	}

	// Extract service account ID from the UID (format: "service-account:2")
	serviceAccountID, err := currentUser.GetServiceAccountID()
	if err != nil {
		b.Logger().Error("rotation: failed to extract service account ID", "error", err, "uid", currentUser.UID)
		return logical.ErrorResponse("error extracting service account ID: %s", err.Error()), nil
	}

	b.Logger().Info("rotation: extracted service account ID", "id", serviceAccountID)

	// Determine token name - add timestamp to ensure uniqueness
	tokenName := fmt.Sprintf("vault-rotated-token-%d", time.Now().Unix())
	if val, ok := data.GetOk("token_name"); ok {
		// User provided name - add timestamp to it for uniqueness
		tokenName = fmt.Sprintf("%s-%d", val.(string), time.Now().Unix())
	}

	// Create new token for the same service account (using the OLD token)
	b.Logger().Info("rotation: creating new token", "name", tokenName, "service_account_id", serviceAccountID)
	newTokenInput := client.CreateServiceAccountTokenInput{
		Name:             tokenName,
		ServiceAccountID: serviceAccountID,
	}

	newToken, err := grafanaClient.CreateServiceAccountToken(newTokenInput)
	if err != nil {
		b.Logger().Error("rotation: failed to create new token", "error", err)
		return logical.ErrorResponse("error creating new service account token: %s", err.Error()), nil
	}

	b.Logger().Info("rotation: new token created", "token_id", newToken.ID, "name", newToken.Name)

	// Update configuration with new token and metadata
	config.Token = newToken.Key
	config.ServiceAccountID = serviceAccountID
	config.TokenID = newToken.ID

	// Save updated configuration (without holding lock - same pattern as pathConfigWrite)
	b.Logger().Info("rotation: saving updated configuration")
	entry, err := logical.StorageEntryJSON(configStoragePath, config)
	if err != nil {
		b.Logger().Error("rotation: failed to encode config", "error", err)
		return nil, fmt.Errorf("error encoding configuration: %w", err)
	}

	b.Logger().Info("rotation: encoded config, now writing to storage")
	err = req.Storage.Put(ctx, entry)
	b.Logger().Info("rotation: storage.Put returned", "error", err)
	if err != nil {
		b.Logger().Error("rotation: failed to save config", "error", err)
		return nil, fmt.Errorf("error saving configuration: %w", err)
	}
	b.Logger().Info("rotation: config saved successfully")

	// Reset client so next invocation picks up new token (reset handles its own locking if needed)
	b.reset()
	b.Logger().Info("rotation: configuration updated and client reset")

	// Now revoke the old token using a client with the NEW token
	// Note: We only revoke if we have the token ID from a previous rotation.
	// On first rotation, we don't revoke the original token as the service account
	// might have multiple tokens in use by other systems. Users should provision
	// with short-lived tokens for initial setup.
	var revokedOldToken bool

	if oldTokenID != 0 && oldServiceAccountID == serviceAccountID {
		// Create a new client with the new token for revocation
		newClient, err := client.New(config.URL, newToken.Key)
		if err != nil {
			b.Logger().Warn("rotation: failed to create client for token revocation", "error", err)
		} else {
			b.Logger().Info("rotation: attempting to revoke old token", "old_token_id", oldTokenID)
			err = newClient.DeleteServiceAccountToken(oldServiceAccountID, oldTokenID)
			if err != nil {
				b.Logger().Warn("rotation: failed to revoke old token", "error", err, "token_id", oldTokenID)
			} else {
				revokedOldToken = true
				b.Logger().Info("rotation: successfully revoked old token", "token_id", oldTokenID)
			}
		}
	} else if oldTokenID == 0 {
		b.Logger().Info("rotation: first rotation, original token not revoked (use short-lived tokens for provisioning)")
	}

	b.Logger().Info("rotation: completed successfully")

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
