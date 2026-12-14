package config

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestChatPrivacyPilotEnv(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("GATEWAY_CHAT_PRIVACY_PILOT", "true")
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.Gateway.ChatPrivacyPilot)
}
func TestPrivacyDefault(t *testing.T) {
	resetViperWithJWTSecret(t)
	t.Setenv("GATEWAY_CHAT_PRIVACY_PILOT", "")
	cfg, err := Load()
	require.NoError(t, err)
	require.True(t, cfg.Gateway.ChatPrivacyPilot)
}
