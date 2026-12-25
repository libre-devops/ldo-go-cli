package tokenstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"

	"github.com/libre-devops/ldo-go-cli/internal/core/brand"
	"github.com/libre-devops/ldo-go-cli/internal/core/errs"
	"github.com/libre-devops/ldo-go-cli/internal/core/keychain"
)

// Sealer encrypts a file so that only this account on this machine can read it, and shows
// whether it was changed since.
type Sealer interface {
	// Seal is data encrypted, with header bound to it.
	Seal(data, header []byte) ([]byte, error)
	// Open is the data that Seal was given with the same header, or false for anything else.
	// The error is for a key that cannot be reached: what was sealed may be good, so is kept.
	Open(sealed, header []byte) ([]byte, bool, error)
}

// sealedHeader starts an encrypted file: what it is, and which layout. It is bound to what
// follows it, so neither can be changed. A later layout takes another number, and this
// version then leaves its file alone.
var sealedHeader = []byte(brand.Command + " sign-ins, encrypted: 1\n")

// instead is what to do where a sign-in cannot be encrypted.
const instead = `set token_cache to "file" or "memory" in the profile`

// keySealer encrypts with AES-256-GCM, with a random key kept in the keychain (macOS and
// Linux; Windows encrypts for the account itself).
type keySealer struct{ keys keychain.Store }

const (
	keyName = "key"
	keySize = 32
)

func newKeySealer(open keychain.Opener) keySealer {
	return keySealer{open.Store(keychain.Options{Service: brand.Command + "-sign-in", Instead: instead})}
}

func (s keySealer) Seal(data, header []byte) ([]byte, error) {
	key, found, err := s.key()
	if err != nil {
		return nil, err
	}
	if !found {
		// Only when the keychain says it has none: not when it is locked or out of reach, as
		// another key would make what is sealed with this one worthless.
		key = make([]byte, keySize)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := s.keys.Save(keyName, base64.StdEncoding.EncodeToString(key)); err != nil {
			return nil, outOfReach(err)
		}
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nil, data, header), nil
}

func (s keySealer) Open(sealed, header []byte) ([]byte, bool, error) {
	key, found, err := s.key()
	if err != nil || !found {
		return nil, false, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, false, err
	}
	data, err := gcm.Open(nil, nil, sealed, header)
	return data, err == nil, nil
}

// key is the key in the keychain, and whether there is one.
func (s keySealer) key() ([]byte, bool, error) {
	text, found, err := s.keys.Load(keyName)
	if err != nil || !found {
		return nil, false, outOfReach(err)
	}
	key, err := base64.StdEncoding.DecodeString(text)
	return key, err == nil && len(key) == keySize, nil
}

// newGCM is AES-256-GCM with a random nonce of its own for each file, written before it.
func newGCM(key []byte) (cipher.AEAD, error) {
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// outOfReach is the keychain's error as a sign-in's.
func outOfReach(err error) error {
	own := errs.As(err)
	if own == nil {
		return err // none, or the person stopped the run
	}
	return errs.Authf("the sign-in cannot be kept encrypted: %s", own.Message).WithHint("%s", own.Hint)
}
