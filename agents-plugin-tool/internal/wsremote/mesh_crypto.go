package wsremote

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"regexp"

	"golang.org/x/crypto/chacha20poly1305"
)

var meshAccountPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var meshHostPattern = regexp.MustCompile(`^[a-z0-9_-]{8,64}$`)
var meshHashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validMeshDirection(accountID, srcHost, dstHost string) bool {
	return meshAccountPattern.MatchString(accountID) && meshHostPattern.MatchString(srcHost) &&
		meshHostPattern.MatchString(dstHost) && srcHost != dstHost
}

// DeriveMeshKey binds the verified host keys to an account and direction.
func DeriveMeshKey(privateKey, peerPublic []byte, accountID, srcHost, dstHost string) ([]byte, error) {
	if !validMeshDirection(accountID, srcHost, dstHost) {
		return nil, errors.New("wsremote: invalid mesh identity")
	}
	return sharedKey(privateKey, peerPublic, accountID+":"+srcHost+":"+dstHost, "ws-remote-mesh-v1/envelope")
}

func MeshAAD(accountID, srcHost, dstHost, envelopeID string) ([]byte, error) {
	if !validMeshDirection(accountID, srcHost, dstHost) || !bridgeIDPattern.MatchString(envelopeID) {
		return nil, errors.New("wsremote: invalid mesh envelope metadata")
	}
	// Field declaration order is the canonical wire order.
	return json.Marshal(struct {
		V          int    `json:"v"`
		AccountID  string `json:"account_id"`
		SrcHost    string `json:"src_host"`
		DstHost    string `json:"dst_host"`
		EnvelopeID string `json:"envelope_id"`
	}{1, accountID, srcHost, dstHost, envelopeID})
}

func SealMesh(key []byte, accountID, srcHost, dstHost, envelopeID string, plaintext []byte) (string, error) {
	aad, err := MeshAAD(accountID, srcHost, dstHost, envelopeID)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return sealWire(key, nonce, plaintext, aad)
}

func OpenMesh(key []byte, accountID, srcHost, dstHost, envelopeID, ciphertext string) ([]byte, error) {
	aad, err := MeshAAD(accountID, srcHost, dstHost, envelopeID)
	if err != nil {
		return nil, err
	}
	return openWire(key, ciphertext, aad)
}
