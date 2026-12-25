//go:build !windows

package tokenstore

import "github.com/libre-devops/ldo-go-cli/internal/core/keychain"

func systemSealer(open keychain.Opener) Sealer { return newKeySealer(open) }
