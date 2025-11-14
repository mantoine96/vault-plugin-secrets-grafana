#!/usr/bin/env bash
set -euo pipefail

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

# Detect container runtime (podman or docker)
if command -v podman &> /dev/null; then
  CONTAINER_RUNTIME="podman"
  COMPOSE_CMD="podman-compose"
elif command -v docker &> /dev/null; then
  CONTAINER_RUNTIME="docker"
  COMPOSE_CMD="docker compose"
else
  echo -e "${RED}Error: Neither podman nor docker found${NC}"
  exit 1
fi

echo -e "${GREEN}=== Vault-Grafana Plugin Test Setup ===${NC}"
echo -e "Using container runtime: ${YELLOW}${CONTAINER_RUNTIME}${NC}\n"

# Create plugins directory
mkdir -p vault-plugins

# Build and start services
echo -e "${YELLOW}Step 1: Building plugin and starting services...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml up -d plugin-builder
${COMPOSE_CMD} -f docker-compose.test.yml logs plugin-builder

echo -e "\n${YELLOW}Step 2: Starting Vault and Grafana...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml up -d vault grafana

# Wait for services to be healthy
echo -e "\n${YELLOW}Step 3: Waiting for services to be ready...${NC}"
echo -n "Waiting for Vault..."
until ${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault status > /dev/null 2>&1; do
  echo -n "."
  sleep 1
done
echo -e " ${GREEN}Ready!${NC}"

echo -n "Waiting for Grafana..."
until curl --silent --fail http://localhost:3000/api/health > /dev/null 2>&1; do
  echo -n "."
  sleep 1
done
echo -e " ${GREEN}Ready!${NC}"

# Get plugin SHA256
echo -e "\n${YELLOW}Step 4: Calculating plugin SHA256...${NC}"
PLUGIN_SHA256=$(sha256sum vault-plugins/vault-plugin-secrets-grafana | cut -d' ' -f1)
echo "Plugin SHA256: ${PLUGIN_SHA256}"

# Register plugin in Vault
echo -e "\n${YELLOW}Step 5: Registering plugin in Vault...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault plugin register \
  -sha256="${PLUGIN_SHA256}" \
  -command=vault-plugin-secrets-grafana \
  secret vault-plugin-secrets-grafana

# Enable the plugin
echo -e "\n${YELLOW}Step 6: Enabling plugin at path 'grafana'...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault secrets enable \
  -path=grafana \
  -plugin-name=vault-plugin-secrets-grafana \
  plugin

# Create service account in Grafana
echo -e "\n${YELLOW}Step 7: Creating service account in Grafana...${NC}"
SA_RESPONSE=$(curl --silent --fail -X POST \
  -H "Content-Type: application/json" \
  -u admin:admin \
  -d '{"name":"vault-admin","role":"Admin"}' \
  http://localhost:3000/api/serviceaccounts)

SA_ID=$(echo "${SA_RESPONSE}" | grep -o '"id":[0-9]*' | cut -d':' -f2)
echo "Service Account ID: ${SA_ID}"

# Create token for service account
echo -e "\n${YELLOW}Step 8: Creating token for service account...${NC}"
TOKEN_RESPONSE=$(curl --silent --fail -X POST \
  -H "Content-Type: application/json" \
  -u admin:admin \
  -d '{"name":"vault-initial-token"}' \
  "http://localhost:3000/api/serviceaccounts/${SA_ID}/tokens")

GRAFANA_TOKEN=$(echo "${TOKEN_RESPONSE}" | grep -o '"key":"[^"]*' | cut -d'"' -f4)
echo "Grafana Token: ${GRAFANA_TOKEN:0:20}..."

# Configure Vault plugin
echo -e "\n${YELLOW}Step 9: Configuring Vault plugin...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault write grafana/config \
  type=grafana \
  url=http://grafana:3000 \
  token="${GRAFANA_TOKEN}"

echo -e "\n${GREEN}=== Setup Complete! ===${NC}"
echo -e "\nServices:"
echo -e "  - Grafana: ${GREEN}http://localhost:3000${NC} (admin/admin)"
echo -e "  - Vault:   ${GREEN}http://localhost:8200${NC} (token: root)"
echo -e "\nNext steps:"
echo -e "  1. Run ${YELLOW}./test-rotation.sh${NC} to test token rotation"
echo -e "  2. Run ${YELLOW}${COMPOSE_CMD} -f docker-compose.test.yml down -v${NC} to clean up"
