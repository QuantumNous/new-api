package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/relay/channel/siwc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSIWCCallbackBindsStateAndClient(t *testing.T) {
	const redirect = "http://127.0.0.1:1455/auth/callback"
	login := siwcLogin{redirect: redirect, clientID: siwc.DynamicClient, auth: &siwc.Authorization{State: "pending"}}
	for _, suffix := range []string{
		"?code=code&client_id=issued&state=wrong",
		"?code=code&state=pending",
		"?code=code&client_id=dynamic_agent_client&state=pending",
		"?code=code&client_id=issued&state=pending&state=pending",
		"?error=access_denied&state=pending",
	} {
		_, _, err := parseSIWCCallback(redirect+suffix, login)
		assert.Error(t, err)
	}
	code, client, err := parseSIWCCallback(redirect+"?code=code&client_id=issued&state=pending", login)
	require.NoError(t, err)
	assert.Equal(t, "code", code)
	assert.Equal(t, "issued", client)
	login.clientID = client
	_, _, err = parseSIWCCallback(redirect+"?code=code&client_id=changed&state=pending", login)
	assert.Error(t, err)
	_, client, err = parseSIWCCallback(redirect+"?code=code&state=pending", login)
	require.NoError(t, err)
	assert.Equal(t, "issued", client)
}
