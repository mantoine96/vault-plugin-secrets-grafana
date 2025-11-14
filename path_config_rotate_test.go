package vault_plugin_secrets_grafana

import (
	"context"
	"testing"

	"github.com/hashicorp/vault/sdk/logical"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigRotate(t *testing.T) {
	b, storage := getTestBackend(t)

	t.Run("Rotate without config - should fail", func(t *testing.T) {
		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.UpdateOperation,
			Path:      "config/rotate",
			Storage:   storage,
		})

		require.NoError(t, err)
		require.NotNil(t, resp)
		require.True(t, resp.IsError())
		assert.Contains(t, resp.Error().Error(), "backend not configured")
	})

	t.Run("Rotate with cloud config - should fail", func(t *testing.T) {
		// Create a cloud configuration
		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.CreateOperation,
			Path:      "config",
			Storage:   storage,
			Data: map[string]interface{}{
				"type":  GrafanaCloudType,
				"token": "test-cloud-token",
			},
		})
		require.NoError(t, err)

		// Try to rotate
		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.UpdateOperation,
			Path:      "config/rotate",
			Storage:   storage,
		})

		// Should get an error about rotation not being supported
		if err != nil {
			assert.Contains(t, err.Error(), "rotation not supported for type")
		} else {
			require.NotNil(t, resp)
			require.True(t, resp.IsError())
			assert.Contains(t, resp.Error().Error(), "rotation only supported for standalone Grafana")
		}
	})

	t.Run("Rotate with grafana config - structure test", func(t *testing.T) {
		// This test validates the structure but will fail without a real Grafana instance
		// For actual rotation testing, use acceptance tests with VAULT_ACC=1

		// Create a standalone configuration
		_, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.UpdateOperation,
			Path:      "config",
			Storage:   storage,
			Data: map[string]interface{}{
				"type":  GrafanaType,
				"token": "test-token",
				"url":   "http://localhost:3000",
			},
		})
		require.NoError(t, err)

		// Try to rotate - will fail without real Grafana but tests the path registration
		resp, err := b.HandleRequest(context.Background(), &logical.Request{
			Operation: logical.UpdateOperation,
			Path:      "config/rotate",
			Storage:   storage,
			Data: map[string]interface{}{
				"token_name": "my-rotated-token",
			},
		})

		// We expect an error here because we're not connected to a real Grafana
		// But the error should be about connecting to Grafana, not about the path not existing
		if err != nil {
			// Connection error is expected in unit tests
			assert.Contains(t, err.Error(), "error getting current")
		} else if resp != nil && resp.IsError() {
			// Or error response about connection
			assert.Contains(t, resp.Error().Error(), "error getting current")
		}
	})
}

// Acceptance test for rotation - only runs with VAULT_ACC=1
func TestAccConfigRotate(t *testing.T) {
	if !runAcceptanceTests {
		t.SkipNow()
	}

	// This would require setting up a test Grafana instance
	// and creating a service account with proper permissions
	t.Skip("Acceptance test requires manual Grafana setup")
}
