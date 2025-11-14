# Testing Token Rotation

This directory contains a complete Docker Compose setup to test the Grafana service account token rotation feature.

**Note**: The scripts automatically detect whether you're using `podman` or `docker` and adjust commands accordingly.

## Quick Start

```bash
# 1. Run the setup script to build and configure everything
./test-setup.sh

# 2. Test the rotation feature
./test-rotation.sh

# 3. Clean up when done
# For podman:
podman-compose -f docker-compose.test.yml down -v
# For docker:
docker compose -f docker-compose.test.yml down -v
```

## What the Test Does

### Setup (`test-setup.sh`)

1. Builds the Vault plugin from source
2. Starts Grafana and Vault in Docker containers
3. Creates a service account in Grafana with Admin role
4. Generates an initial token for the service account
5. Configures the Vault plugin to use that token

### Rotation Test (`test-rotation.sh`)

The test performs **three rotations** to verify the complete lifecycle:

#### First Rotation
- Creates a new token (rotation-1)
- **Old token is NOT revoked** (token ID wasn't stored yet)
- Token count increases by 1
- Stores the new token ID for future rotations

#### Second Rotation
- Creates a new token (rotation-2)
- **Old token IS revoked** (token ID was stored from rotation 1)
- Token count stays the same (old deleted, new added)
- Verifies automatic revocation works

#### Third Rotation
- Creates a new token (rotation-3)
- **Old token IS revoked** (token ID was stored from rotation 2)
- Token count stays the same
- Confirms consistent rotation behavior

### Expected Results

```
Initial tokens: 1 (vault-initial-token)
After rotation 1: 2 tokens (vault-initial-token, rotation-1)
After rotation 2: 2 tokens (vault-initial-token, rotation-2)  ← rotation-1 deleted
After rotation 3: 2 tokens (vault-initial-token, rotation-3)  ← rotation-2 deleted
```

The `vault-initial-token` remains because its token ID was never stored in the config.

## Manual Testing

If you prefer to test manually:

### 1. Start Services

```bash
docker compose -f docker-compose.test.yml up -d
```

### 2. Access Services

- **Grafana**: http://localhost:3000 (admin/admin)
- **Vault**: http://localhost:8200 (token: root)

### 3. Build and Register Plugin

```bash
# Build plugin
docker compose -f docker-compose.test.yml up plugin-builder

# Get SHA256
PLUGIN_SHA256=$(sha256sum vault-plugins/vault-plugin-secrets-grafana | cut -d' ' -f1)

# Register plugin
docker compose -f docker-compose.test.yml exec vault vault plugin register \
  -sha256="${PLUGIN_SHA256}" \
  -command=vault-plugin-secrets-grafana \
  secret vault-plugin-secrets-grafana

# Enable plugin
docker compose -f docker-compose.test.yml exec vault vault secrets enable \
  -path=grafana \
  -plugin-name=vault-plugin-secrets-grafana \
  plugin
```

### 4. Create Grafana Service Account

In Grafana UI:
1. Go to Administration → Service Accounts
2. Click "Add service account"
3. Name: `vault-admin`
4. Role: `Admin`
5. Click "Add token" and copy the token

Or via API:

```bash
# Create service account
curl -X POST -H "Content-Type: application/json" \
  -u admin:admin \
  -d '{"name":"vault-admin","role":"Admin"}' \
  http://localhost:3000/api/serviceaccounts

# Create token (replace SA_ID)
curl -X POST -H "Content-Type: application/json" \
  -u admin:admin \
  -d '{"name":"vault-initial-token"}' \
  http://localhost:3000/api/serviceaccounts/SA_ID/tokens
```

### 5. Configure Vault Plugin

```bash
docker compose -f docker-compose.test.yml exec vault vault write grafana/config \
  type=grafana \
  url=http://grafana:3000 \
  token="<GRAFANA_TOKEN>"
```

### 6. Test Rotation

```bash
# First rotation
docker compose -f docker-compose.test.yml exec vault vault write grafana/config/rotate \
  token_name="rotation-1"

# Check Grafana tokens (should see original + rotation-1)
curl -u admin:admin http://localhost:3000/api/serviceaccounts/SA_ID/tokens

# Second rotation
docker compose -f docker-compose.test.yml exec vault vault write grafana/config/rotate \
  token_name="rotation-2"

# Check Grafana tokens (rotation-1 should be deleted, rotation-2 added)
curl -u admin:admin http://localhost:3000/api/serviceaccounts/SA_ID/tokens

# Third rotation
docker compose -f docker-compose.test.yml exec vault vault write grafana/config/rotate \
  token_name="rotation-3"

# Check Grafana tokens (rotation-2 should be deleted, rotation-3 added)
curl -u admin:admin http://localhost:3000/api/serviceaccounts/SA_ID/tokens
```

### 7. Verify Plugin Still Works

```bash
# Create a role
docker compose -f docker-compose.test.yml exec vault vault write grafana/roles/test \
  role=Viewer

# Generate credentials
docker compose -f docker-compose.test.yml exec vault vault read grafana/creds/test
```

## Troubleshooting

### Plugin build fails

```bash
# Check build logs
docker compose -f docker-compose.test.yml logs plugin-builder
```

### Vault can't find plugin

```bash
# Verify plugin exists and is executable
ls -la vault-plugins/

# Check SHA256 matches
docker compose -f docker-compose.test.yml exec vault vault plugin list secret
```

### Grafana API errors

```bash
# Check Grafana logs
docker compose -f docker-compose.test.yml logs grafana

# Verify service account exists
curl -u admin:admin http://localhost:3000/api/serviceaccounts/search
```

## Cleanup

```bash
# Stop and remove all containers, volumes, and built plugin
docker compose -f docker-compose.test.yml down -v
rm -rf vault-plugins/
```

## Understanding the Rotation Mechanism

### How It Works

1. **Introspection**: Calls `/api/user` to get the current service account ID
2. **Token Creation**: Creates a new token for the same service account
3. **Metadata Storage**: Stores the new token ID and service account ID in Vault config
4. **Token Revocation**: On subsequent rotations, deletes the previously stored token ID
5. **Config Update**: Updates Vault config with the new token

### Why the First Token Isn't Revoked

The initial token created manually doesn't have its token ID stored in the Vault config. After the first rotation, all subsequent rotations will properly revoke the old token before creating a new one.

### Security Considerations

- **No Downtime**: New token is created and saved before old token is revoked
- **Graceful Degradation**: If revocation fails, rotation continues but logs a warning
- **Audit Trail**: All rotations are logged in Vault and Grafana audit logs
- **Manual Cleanup**: The initial token should be manually revoked in Grafana after the first rotation if desired
