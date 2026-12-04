package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/razorpay/slashdocs/api/internal/safety"
	"github.com/razorpay/slashdocs/api/internal/server"
	"github.com/razorpay/slashdocs/api/internal/systemone"
)

// loadSystemOne returns the client of the decision models, or nil when
// SLASHDOCS_SYSTEM_ONE_URL is not set. The default primary model runs
// in-house, so the text of documents stays with us. The secondary model is
// optional, and answers when the primary model fails.
func loadSystemOne() (*systemone.Client, error) {
	url := strings.TrimSpace(os.Getenv("SLASHDOCS_SYSTEM_ONE_URL"))
	if url == "" {
		return nil, nil
	}
	models := []string{envOrDefault("SLASHDOCS_SYSTEM_ONE_PRIMARY_MODEL", "mash-s1-dot1")}
	if secondary := strings.TrimSpace(os.Getenv("SLASHDOCS_SYSTEM_ONE_SECONDARY_MODEL")); secondary != "" {
		models = append(models, secondary)
	}
	client, err := systemone.New(systemone.Config{
		URL:    url,
		APIKey: strings.TrimSpace(os.Getenv("SLASHDOCS_SYSTEM_ONE_API_KEY")),
		Models: models,
	})
	if err != nil {
		return nil, fmt.Errorf("SLASHDOCS_SYSTEM_ONE_URL is set, but %w", err)
	}
	return client, nil
}

// loadSafetyCheck returns the option that asks the decision model whether a
// write describes a security incident or holds a secret, or nil when System
// One is not set.
func loadSafetyCheck() (server.Option, error) {
	model, err := loadSystemOne()
	if model == nil || err != nil {
		return nil, err
	}
	threshold, err := strconv.ParseFloat(envOrDefault("SLASHDOCS_SAFETY_CHECK_THRESHOLD", "0.8"), 64)
	if err != nil {
		return nil, fmt.Errorf("SLASHDOCS_SAFETY_CHECK_THRESHOLD must be a number: %w", err)
	}
	timeout, err := positiveDurationEnv("SLASHDOCS_SAFETY_CHECK_TIMEOUT", 4*time.Second)
	if err != nil {
		return nil, err
	}
	maxParts, err := strconv.Atoi(envOrDefault("SLASHDOCS_SAFETY_CHECK_MAX_PARTS", "8"))
	if err != nil {
		return nil, fmt.Errorf("SLASHDOCS_SAFETY_CHECK_MAX_PARTS must be a whole number: %w", err)
	}
	checker, err := safety.New(safety.Config{
		Model:                model,
		IncidentInstructions: envOrDefault("SLASHDOCS_SAFETY_CHECK_INCIDENT_INSTRUCTIONS", safety.DefaultIncidentInstructions),
		SecretsInstructions:  envOrDefault("SLASHDOCS_SAFETY_CHECK_SECRETS_INSTRUCTIONS", safety.DefaultSecretsInstructions),
		Threshold:            threshold,
		Timeout:              timeout,
		MaxParts:             maxParts,
	})
	if err != nil {
		return nil, fmt.Errorf("the safety check: %w", err)
	}
	return server.WithSafetyCheck(checker), nil
}
