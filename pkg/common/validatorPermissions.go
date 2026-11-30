// Copyright (c) 2023 AccelByte Inc. All Rights Reserved.
// This is licensed software from AccelByte Inc, for limitations
// and restrictions contact your company contract manager.

package common

import (
	"errors"
	"fmt"

	"github.com/AccelByte/accelbyte-go-sdk/services-api/pkg/service/iam"
)

const actionRead = 2

// validatorPermissions are the permissions this app's own client needs for Validator to check
// access tokens: it reads the namespace, and the permissions of each role in a user token.
var validatorPermissions = []iam.Permission{
	{Resource: "ADMIN:ROLE", Action: actionRead},
	{Resource: "ADMIN:NAMESPACE:{namespace}:NAMESPACE", Action: actionRead},
}

// CheckValidatorPermissions reports each permission in validatorPermissions that the app's own
// access token lacks. Without them, requests are denied with an error that names the permission
// the endpoint requires, not the one the app is missing.
func CheckValidatorPermissions(appToken string) error {
	if Validator == nil {
		return nil
	}

	namespace := GetNamespace()
	var errs []error
	for _, permission := range validatorPermissions {
		if err := Validator.Validate(appToken, &permission, &namespace, nil); err != nil {
			errs = append(errs, fmt.Errorf("%s [READ]: %w", permission.Resource, err))
		}
	}
	return errors.Join(errs...)
}
