//go:build !darwin && !linux

package streams

import "errors"

func get(string, string) ([]byte, error) { return nil, errors.ErrUnsupported }

func set(string, string, []byte) error { return errors.ErrUnsupported }

func remove(string, string) error { return errors.ErrUnsupported }

func list(string) ([]string, error) { return nil, errors.ErrUnsupported }
