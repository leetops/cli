package app

import (
	"context"
	"errors"
)

// verifyImage refuses every published image until signatures can be checked.
func verifyImage(context.Context, string) error {
	return errors.New("this version cannot check signatures yet")
}
