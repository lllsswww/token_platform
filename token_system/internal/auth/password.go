package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

// InitialPassword is the only initial password for an admin-created sub account.
const InitialPassword = "123456"

// CheckPassword accepts the same bounds bcrypt can store: at least 6 characters, at most 72 bytes.
func CheckPassword(plain string) error {
	if len(plain) < 6 {
		return errors.New("password must be at least 6 characters")
	}
	if len(plain) > 72 {
		return errors.New("password must be at most 72 bytes")
	}
	return nil
}

const bcryptCost = bcrypt.DefaultCost

// dummyHash is compared when the user is missing so timing does not leak existence.
var dummyHash = []byte("$2a$10$C6UzMDM.H6dfI/f/IKcEeOWqiEo/Xh0sNwv/x.nH0k1q8GqS0dK1a")

func HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func VerifyPassword(hash, plain string) bool {
	if hash == "" {
		_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(plain))
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

func dummyVerify(plain string) {
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(plain))
}
