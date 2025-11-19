package client

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

type CreateServiceAccountInput struct {
	Name       string `json:"name"`
	Role       string `json:"role"`
	IsDisabled *bool  `json:"isDisabled,omitempty"`
}

type CreateServiceAccountTokenInput struct {
	Name             string `json:"name"`
	ServiceAccountID int64  `json:"-"`
	SecondsToLive    int64  `json:"secondsToLive,omitempty"`
}

type ServiceAccount struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Login      string     `json:"login"`
	OrgID      int64      `json:"orgId"`
	IsDisabled bool       `json:"isDisabled"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  *time.Time `json:"updatedAt"`
	AvatarURL  string     `json:"avatarUrl"`
	Role       string     `json:"role"`
	Teams      []string   `json:"teams"`
}

type ServiceAccountToken struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

func (g *Grafana) CreateServiceAccount(input CreateServiceAccountInput) (ServiceAccount, error) {
	result := ServiceAccount{}

	data, err := json.Marshal(input)
	if err != nil {
		return result, fmt.Errorf("error marshalling input: %w", err)
	}

	err = g.do(http.MethodPost, "/api/serviceaccounts", nil, data, &result)

	if err != nil {
		return result, fmt.Errorf("error creating service account: %w", err)
	}

	return result, nil
}

func (g *Grafana) DeleteServiceAccount(serviceAccountID int64) error {
	err := g.do(http.MethodDelete, fmt.Sprintf("/api/serviceaccounts/%d", serviceAccountID), nil, nil, nil)

	if err != nil {
		return fmt.Errorf("error deleting service account: %w", err)
	}

	return nil
}

func (g *Grafana) CreateServiceAccountToken(input CreateServiceAccountTokenInput) (ServiceAccountToken, error) {

	result := ServiceAccountToken{}

	data, err := json.Marshal(input)
	if err != nil {
		return result, fmt.Errorf("error marshalling input: %w", err)
	}

	err = g.do(http.MethodPost, fmt.Sprintf("/api/serviceaccounts/%d/tokens", input.ServiceAccountID), nil, data, &result)

	if err != nil {
		return result, fmt.Errorf("error creating service account token: %w", err)
	}

	return result, nil
}

// CurrentUser represents the authenticated user or service account
type CurrentUser struct {
	ID             int64  `json:"id"`
	UID            string `json:"uid"`
	Login          string `json:"login"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	OrgID          int64  `json:"orgId"`
	IsGrafanaAdmin bool   `json:"isGrafanaAdmin"`
}

// GetCurrentUser returns information about the currently authenticated user or service account
func (g *Grafana) GetCurrentUser() (CurrentUser, error) {
	result := CurrentUser{}

	err := g.do(http.MethodGet, "/api/user", nil, nil, &result)
	if err != nil {
		return result, fmt.Errorf("error getting current user: %w", err)
	}

	return result, nil
}

// IsServiceAccount checks if the current user is a service account
// Service accounts have UIDs like "service-account:2"
func (u *CurrentUser) IsServiceAccount() bool {
	return len(u.UID) >= 16 && u.UID[:16] == "service-account:"
}

// GetServiceAccountID extracts the service account ID from the UID
// Service account UIDs are in the format "service-account:ID"
func (u *CurrentUser) GetServiceAccountID() (int64, error) {
	if !u.IsServiceAccount() {
		return 0, fmt.Errorf("not a service account")
	}

	// Parse the ID from "service-account:2" format
	var id int64
	_, err := fmt.Sscanf(u.UID, "service-account:%d", &id)
	if err != nil {
		return 0, fmt.Errorf("error parsing service account ID from UID '%s': %w", u.UID, err)
	}

	return id, nil
}

// ServiceAccountTokenInfo represents metadata about a service account token (without the secret key)
type ServiceAccountTokenInfo struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Created   string `json:"created"`
	IsRevoked bool   `json:"isRevoked"`
}

// ListServiceAccountTokens lists all tokens for a service account
func (g *Grafana) ListServiceAccountTokens(serviceAccountID int64) ([]ServiceAccountTokenInfo, error) {
	var result []ServiceAccountTokenInfo

	err := g.do(http.MethodGet, fmt.Sprintf("/api/serviceaccounts/%d/tokens", serviceAccountID), nil, nil, &result)
	if err != nil {
		return nil, fmt.Errorf("error listing service account tokens: %w", err)
	}

	return result, nil
}

// DeleteServiceAccountToken deletes a specific token for a service account
func (g *Grafana) DeleteServiceAccountToken(serviceAccountID, tokenID int64) error {
	err := g.do(http.MethodDelete, fmt.Sprintf("/api/serviceaccounts/%d/tokens/%d", serviceAccountID, tokenID), nil, nil, nil)
	if err != nil {
		return fmt.Errorf("error deleting service account token: %w", err)
	}

	return nil
}
