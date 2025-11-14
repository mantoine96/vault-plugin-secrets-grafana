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
		HelpDescription: `This will rotate the service account token used to access Grafana from this plugin. A new token is created for the same service account. Only works for standalone Grafana instances (type=grafana). Note: The old token will remain valid and should be manually revoked.`,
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

	// Determine token name
	tokenName := "vault-rotated-token"
	if val, ok := data.GetOk("token_name"); ok {
		tokenName = val.(string)
	}

	// Create new token for the same service account
	newTokenInput := client.CreateServiceAccountTokenInput{
		Name:             tokenName,
		ServiceAccountID: serviceAccountID,
	}

	newToken, err := grafanaClient.CreateServiceAccountToken(newTokenInput)
	if err != nil {
		return logical.ErrorResponse("error creating new service account token: %s", err.Error()), err
	}

	// Update configuration with new token
	config.Token = newToken.Key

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

	return &logical.Response{
		Data: map[string]interface{}{
			"service_account_id":    serviceAccountID,
			"service_account_login": currentUser.Login,
			"new_token_name":        newToken.Name,
			"message":               "Token rotated successfully. Note: The old token remains valid and should be manually revoked if needed.",
		},
	}, nil
}
