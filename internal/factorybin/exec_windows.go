//go:build windows

package factorybin

import "errors"

func execFactory(string, []string) error { return errors.New("factory is not available on windows") }
