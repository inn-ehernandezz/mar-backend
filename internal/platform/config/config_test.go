package config

import (
	"strings"
	"testing"
)

func TestDefaultsValidateInDevelopment(t *testing.T) {
	cfg := defaults()
	cfg.Env = EnvDevelopment

	if err := cfg.Validate(); err != nil {
		t.Fatalf("the default configuration must be valid in development: %v", err)
	}
}

func TestValidateRejectsMockInferenceInProduction(t *testing.T) {
	cfg := defaults()
	cfg.Env = EnvProduction
	cfg.Qdrant.URL = "https://qdrant.example.azure.net"
	cfg.Blob.Endpoint = "https://acct.blob.core.windows.net"
	cfg.Table.Endpoint = "https://acct.table.core.windows.net"
	cfg.Inference.MockEnabled = true

	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error for enabling mock inference in production")
	}
	if !strings.Contains(err.Error(), "MAR_INFERENCE_MOCK_ENABLED") {
		t.Errorf("the error must mention MAR_INFERENCE_MOCK_ENABLED: %v", err)
	}
}

func TestValidateRejectsLocalEndpointsInProduction(t *testing.T) {
	cfg := defaults()
	cfg.Env = EnvProduction

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected an error for using local endpoints in production")
	}
}

func TestValidateAcceptsRemoteEndpointsInProduction(t *testing.T) {
	cfg := defaults()
	cfg.Env = EnvProduction
	cfg.Qdrant.URL = "https://qdrant.example.azure.net"
	cfg.Blob.Endpoint = "https://acct.blob.core.windows.net"
	cfg.Table.Endpoint = "https://acct.table.core.windows.net"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("the production configuration must be valid: %v", err)
	}
}

func TestValidateRejectsDevTenantInProduction(t *testing.T) {
	cfg := defaults()
	cfg.Env = EnvProduction
	cfg.Qdrant.URL = "https://qdrant.example.azure.net"
	cfg.Blob.Endpoint = "https://acct.blob.core.windows.net"
	cfg.Table.Endpoint = "https://acct.table.core.windows.net"
	cfg.Tenancy.DevTenant = "dev"

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected an error for defining a development tenant in production")
	}
}

func TestSafeSummaryOmitsSecrets(t *testing.T) {
	cfg := defaults()
	cfg.Blob.AccountKey = "secreto-de-prueba"
	cfg.Qdrant.APIKey = "clave-qdrant"

	summary := cfg.SafeSummary()
	for key, value := range summary {
		if text, ok := value.(string); ok && strings.Contains(text, "secreto-de-prueba") {
			t.Errorf("the summary must not expose secrets (key %q)", key)
		}
	}
}
