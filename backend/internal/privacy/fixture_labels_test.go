package privacy

import (
	"github.com/stretchr/testify/require"
	"os"
	"testing"
)

func TestModelCredentialOverridesDictionary(t *testing.T) {
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		t.Skip("requires local model")
	}
	detect, err := LoadModel(dir)
	require.NoError(t, err)
	// Pinned INT8 misclassifies parts of this synthetic identifier as common_secret.
	// A dictionary match must never override the secret verdict.
	_, err = detect("Echo QuartzDawnFixture")
	require.ErrorIs(t, err, ErrBlocked)
}
