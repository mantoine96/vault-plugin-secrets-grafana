#!/usr/bin/env bash
set -euo pipefail

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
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

echo -e "${GREEN}=== Testing Grafana Token Rotation ===${NC}"
echo -e "Using container runtime: ${YELLOW}${CONTAINER_RUNTIME}${NC}\n"

# Helper function to get service account tokens from Grafana
get_sa_tokens() {
  local sa_id=$1
  curl --silent --fail -u admin:admin \
    "http://localhost:3000/api/serviceaccounts/${sa_id}/tokens"
}

# Helper function to count tokens
count_tokens() {
  local sa_id=$1
  get_sa_tokens "${sa_id}" | grep -o '"id":' | wc -l | tr -d ' '
}

# Get current config
echo -e "${YELLOW}Current Vault Configuration:${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault read grafana/config

# Get service account ID from Grafana
echo -e "\n${YELLOW}Getting service account information...${NC}"
SA_LIST=$(curl --silent --fail -u admin:admin http://localhost:3000/api/serviceaccounts/search)
SA_ID=$(echo "${SA_LIST}" | grep -o '"id":[0-9]*' | head -1 | cut -d':' -f2)
echo "Service Account ID: ${SA_ID}"

# Count initial tokens
INITIAL_TOKEN_COUNT=$(count_tokens "${SA_ID}")
echo "Initial token count: ${INITIAL_TOKEN_COUNT}"

# First Rotation
echo -e "\n${BLUE}=== First Rotation ===${NC}"
echo -e "${YELLOW}Running first rotation (old token won't be revoked)...${NC}"
ROTATION1=$(${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault write -format=json grafana/config/rotate token_name="rotation-1")
echo "${ROTATION1}" | grep -o '"message":"[^"]*' | cut -d'"' -f4

# Check token count after first rotation
sleep 2
TOKEN_COUNT_AFTER_1=$(count_tokens "${SA_ID}")
echo "Token count after rotation 1: ${TOKEN_COUNT_AFTER_1}"
echo -e "Expected: ${INITIAL_TOKEN_COUNT} + 1 = $((INITIAL_TOKEN_COUNT + 1))"

if [ "${TOKEN_COUNT_AFTER_1}" -eq "$((INITIAL_TOKEN_COUNT + 1))" ]; then
  echo -e "${GREEN}✓ Token count is correct (old token not revoked as expected)${NC}"
else
  echo -e "${RED}✗ Token count mismatch!${NC}"
fi

# List tokens
echo -e "\n${YELLOW}Tokens in Grafana after rotation 1:${NC}"
get_sa_tokens "${SA_ID}" | grep -o '"name":"[^"]*' | cut -d'"' -f4

# Second Rotation
echo -e "\n${BLUE}=== Second Rotation ===${NC}"
echo -e "${YELLOW}Running second rotation (old token SHOULD be revoked)...${NC}"
ROTATION2=$(${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault write -format=json grafana/config/rotate token_name="rotation-2")
echo "${ROTATION2}" | grep -o '"message":"[^"]*' | cut -d'"' -f4

# Check token count after second rotation
sleep 2
TOKEN_COUNT_AFTER_2=$(count_tokens "${SA_ID}")
echo "Token count after rotation 2: ${TOKEN_COUNT_AFTER_2}"
echo -e "Expected: ${TOKEN_COUNT_AFTER_1} (old token revoked, new token added)"

if [ "${TOKEN_COUNT_AFTER_2}" -eq "${TOKEN_COUNT_AFTER_1}" ]; then
  echo -e "${GREEN}✓ Token count is correct (old token was revoked)${NC}"
else
  echo -e "${RED}✗ Token count mismatch!${NC}"
fi

# List tokens
echo -e "\n${YELLOW}Tokens in Grafana after rotation 2:${NC}"
get_sa_tokens "${SA_ID}" | grep -o '"name":"[^"]*' | cut -d'"' -f4

# Third Rotation
echo -e "\n${BLUE}=== Third Rotation ===${NC}"
echo -e "${YELLOW}Running third rotation to verify consistent behavior...${NC}"
ROTATION3=$(${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault write -format=json grafana/config/rotate token_name="rotation-3")
echo "${ROTATION3}" | grep -o '"message":"[^"]*' | cut -d'"' -f4

# Check token count after third rotation
sleep 2
TOKEN_COUNT_AFTER_3=$(count_tokens "${SA_ID}")
echo "Token count after rotation 3: ${TOKEN_COUNT_AFTER_3}"
echo -e "Expected: ${TOKEN_COUNT_AFTER_2} (old token revoked, new token added)"

if [ "${TOKEN_COUNT_AFTER_3}" -eq "${TOKEN_COUNT_AFTER_2}" ]; then
  echo -e "${GREEN}✓ Token count is correct (rotation working consistently)${NC}"
else
  echo -e "${RED}✗ Token count mismatch!${NC}"
fi

# List final tokens
echo -e "\n${YELLOW}Final tokens in Grafana:${NC}"
get_sa_tokens "${SA_ID}" | grep -o '"name":"[^"]*' | cut -d'"' -f4

# Final verification
echo -e "\n${GREEN}=== Test Summary ===${NC}"
echo -e "Initial tokens: ${INITIAL_TOKEN_COUNT}"
echo -e "After rotation 1: ${TOKEN_COUNT_AFTER_1} (expected: $((INITIAL_TOKEN_COUNT + 1)))"
echo -e "After rotation 2: ${TOKEN_COUNT_AFTER_2} (expected: ${TOKEN_COUNT_AFTER_1})"
echo -e "After rotation 3: ${TOKEN_COUNT_AFTER_3} (expected: ${TOKEN_COUNT_AFTER_2})"

# Verify the plugin still works with the new token
echo -e "\n${YELLOW}Verifying plugin functionality with rotated token...${NC}"
${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault write grafana/roles/test-role \
  role=Viewer

CREDS=$(${COMPOSE_CMD} -f docker-compose.test.yml exec vault vault read -format=json grafana/creds/test-role)
if echo "${CREDS}" | grep -q '"token"'; then
  echo -e "${GREEN}✓ Plugin can still generate credentials with rotated token${NC}"
else
  echo -e "${RED}✗ Plugin failed to generate credentials${NC}"
fi

echo -e "\n${GREEN}=== Rotation Test Complete! ===${NC}"
