package main

import (
	"flag"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListenAddress(t *testing.T) {
	t.Run("defaults to port 3000", func(t *testing.T) {
		address, err := listenAddress(nil)
		require.NoError(t, err)
		assert.Equal(t, ":3000", address)
	})

	t.Run("uses --port", func(t *testing.T) {
		address, err := listenAddress([]string{"--port", "8080"})
		require.NoError(t, err)
		assert.Equal(t, ":8080", address)
	})

	t.Run("stops on --help", func(t *testing.T) {
		_, err := listenAddress([]string{"--help"})
		assert.ErrorIs(t, err, flag.ErrHelp)
	})

	for _, args := range [][]string{
		{"--port", ""},
		{"--port", "http"},
		{"--port", "-1"},
		{"--port", "65536"},
		{"--port"},
		{"8080"},
	} {
		t.Run("rejects "+strings.Join(args, " "), func(t *testing.T) {
			_, err := listenAddress(args)
			assert.Error(t, err)
		})
	}
}
