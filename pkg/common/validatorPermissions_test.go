// Copyright (c) 2023 AccelByte Inc. All Rights Reserved.
// This is licensed software from AccelByte Inc, for limitations
// and restrictions contact your company contract manager.

package common

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AccelByte/accelbyte-go-sdk/services-api/pkg/service/iam"
	"github.com/AccelByte/accelbyte-go-sdk/services-api/pkg/utils/auth/validator"
)

// grantingValidator accepts a token only for the resources it was given.
type grantingValidator struct {
	granted map[string]bool
}

func (grantingValidator) Initialize(...context.Context) error { return nil }

func (v grantingValidator) Validate(_ string, permission *iam.Permission, namespace *string, _ *string) error {
	resource := strings.ReplaceAll(permission.Resource, "{namespace}", *namespace)
	if v.granted[resource] {
		return nil
	}
	return errors.New("insufficient permissions")
}

func withValidator(t *testing.T, v validator.AuthTokenValidator) {
	t.Helper()

	previous := Validator
	Validator = v
	t.Cleanup(func() { Validator = previous })
}

func TestCheckValidatorPermissions(t *testing.T) {
	t.Setenv("AB_NAMESPACE", "my-game")

	tests := []struct {
		name        string
		granted     []string
		wantMissing []string
	}{
		{
			name:    "all granted",
			granted: []string{"ADMIN:ROLE", "ADMIN:NAMESPACE:my-game:NAMESPACE"},
		},
		{
			name:        "role read missing",
			granted:     []string{"ADMIN:NAMESPACE:my-game:NAMESPACE"},
			wantMissing: []string{"ADMIN:ROLE [READ]"},
		},
		{
			name:        "none granted",
			wantMissing: []string{"ADMIN:ROLE [READ]", "ADMIN:NAMESPACE:{namespace}:NAMESPACE [READ]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			granted := map[string]bool{}
			for _, resource := range tt.granted {
				granted[resource] = true
			}
			withValidator(t, grantingValidator{granted: granted})

			err := CheckValidatorPermissions("app-token")
			if len(tt.wantMissing) == 0 {
				if err != nil {
					t.Fatalf("CheckValidatorPermissions: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckValidatorPermissions returned no error, want %v missing", tt.wantMissing)
			}
			for _, missing := range tt.wantMissing {
				if !strings.Contains(err.Error(), missing) {
					t.Errorf("error %q does not name %s", err, missing)
				}
			}
		})
	}
}

func TestCheckValidatorPermissionsWithoutValidator(t *testing.T) {
	withValidator(t, nil)

	if err := CheckValidatorPermissions("app-token"); err != nil {
		t.Errorf("CheckValidatorPermissions with auth disabled: %v", err)
	}
}
