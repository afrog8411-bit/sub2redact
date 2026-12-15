package setup

import (
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestPrivacyKeyForNewInstall(t *testing.T) {
	var generated []string
	for _, env := range []string{"", "", strings.Repeat("9A", 32)} {
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("TOTP_ENCRYPTION_KEY", env)
		require.NoError(t, writeConfigFile(&SetupConfig{}))
		data, err := os.ReadFile(GetConfigFilePath())
		require.NoError(t, err)
		var doc struct {
			Totp map[string]string `yaml:"totp"`
		}
		require.NoError(t, yaml.Unmarshal(data, &doc))
		if env != "" {
			require.Empty(t, doc.Totp)
			require.False(t, strings.Contains(string(data), env))
			continue
		}
		key := doc.Totp["encryption_key"]
		require.NoError(t, (config.TotpConfig{EncryptionKey: key, EncryptionKeyConfigured: true}).ValidatePrivacyKey())
		generated = append(generated, key)
	}
	require.True(t, generated[0] != generated[1])
}

func TestPrivacyKeyRejectsTransientOrInvalid(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	key := config.TotpConfig{EncryptionKey: strings.Repeat("1a", 32)}
	require.Error(t, key.ValidatePrivacyKey())
	for _, bad := range []string{"incomplete", strings.Repeat("zz", 32), strings.Repeat("af", 33)} {
		t.Setenv("TOTP_ENCRYPTION_KEY", bad)
		err := writeConfigFile(&SetupConfig{})
		require.Error(t, err)
		require.NotContains(t, err.Error(), bad)
		require.NoFileExists(t, GetConfigFilePath())
	}
}
