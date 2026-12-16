// internal/accounts/keys.go - public keys in OpenSSH's one-line format: read
// authorized_keys, check what a person pastes or uploads.
package accounts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"strings"

	"cortex/api/internal/types"
)

// keyTypes are the key types sshd takes by default, with the size a fixed
// one has (0: read from the key).
var keyTypes = map[string]int{
	"ssh-ed25519": 256, "ssh-rsa": 0,
	"ecdsa-sha2-nistp256": 256, "ecdsa-sha2-nistp384": 384, "ecdsa-sha2-nistp521": 521,
	"sk-ssh-ed25519@openssh.com": 256, "sk-ecdsa-sha2-nistp256@openssh.com": 256,
}

// minRSABits is the smallest RSA key Cortex adds.
const minRSABits = 2048

// field reads one length-prefixed string of an SSH wire blob.
func field(b []byte) (val, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	if uint64(n) > uint64(len(b)-4) {
		return nil, nil, false
	}
	return b[4 : 4+n], b[4+n:], true
}

// parseKey reads one authorized_keys line. ok is false for a blank line, a
// comment or anything that is not a key. The options before the type may
// hold spaces inside quotes, so the type is looked for outside them.
func parseKey(line string) (k types.SSHKey, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return k, false
	}
	start, quoted := 0, false
	for i := 0; i <= len(line); i++ {
		if i < len(line) {
			if line[i] == '"' && (i == 0 || line[i-1] != '\\') {
				quoted = !quoted
			}
			if quoted || (line[i] != ' ' && line[i] != '\t') {
				continue
			}
		}
		word := line[start:i]
		if _, known := keyTypes[word]; known && i < len(line) {
			k, ok = readBlob(word, line[i:])
			k.Restricted = start > 0
			return k, ok
		}
		start = i + 1
	}
	return k, false
}

// readBlob checks that the base64 after the type is a key of that type.
func readBlob(typ, rest string) (types.SSHKey, bool) {
	f := strings.Fields(rest)
	if len(f) == 0 {
		return types.SSHKey{}, false
	}
	blob, err := base64.StdEncoding.DecodeString(f[0])
	if err != nil {
		return types.SSHKey{}, false
	}
	name, body, ok := field(blob)
	if !ok || string(name) != typ {
		return types.SSHKey{}, false
	}
	bits := keyTypes[typ]
	first, body, ok := field(body)
	if !ok {
		return types.SSHKey{}, false
	}
	if typ == "ssh-rsa" { // exponent, then modulus
		mod, _, ok := field(body)
		if !ok {
			return types.SSHKey{}, false
		}
		bits = new(big.Int).SetBytes(mod).BitLen()
	} else if typ == "ssh-ed25519" && len(first) != 32 {
		return types.SSHKey{}, false
	}
	sum := sha256.Sum256(blob)
	return types.SSHKey{Type: typ, Bits: bits, Comment: strings.Join(f[1:], " "),
		Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])}, true
}

func parseKeys(text string) []types.SSHKey {
	out := []types.SSHKey{}
	for _, l := range strings.Split(text, "\n") {
		if k, ok := parseKey(l); ok {
			out = append(out, k)
		}
	}
	return out
}

// checkKeys reads what a person adds: one public key a line, nothing else.
// It returns the clean lines. A private key is named as such and never
// echoed back.
func checkKeys(text string) ([]string, error) {
	if strings.Contains(text, "PRIVATE KEY") || strings.HasPrefix(strings.TrimSpace(text), "PuTTY-User-Key-File") {
		return nil, invalid("that is a private key, which must stay on your computer: use the file ending in .pub")
	}
	if strings.Contains(text, "SSH2 PUBLIC KEY") {
		return nil, invalid("that key is in the SSH2 format: convert it with ssh-keygen -i -f <file>")
	}
	if len(text) > maxKeysText {
		return nil, invalid("too much text for public keys")
	}
	var out []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' {
			continue
		}
		k, ok := parseKey(l)
		switch {
		case strings.HasPrefix(l, "ssh-dss"):
			return nil, invalid("DSA keys are too weak for SSH: make one with ssh-keygen -t ed25519")
		case !ok:
			return nil, invalid("that is not an SSH public key: it starts with ssh-ed25519, ssh-rsa or ecdsa-sha2")
		case k.Restricted:
			return nil, invalid("keys with options before the type are not added from here")
		case k.Type == "ssh-rsa" && k.Bits < minRSABits:
			return nil, invalid("that RSA key has %d bits, the least is %d: make one with ssh-keygen -t ed25519", k.Bits, minRSABits)
		}
		for _, r := range l {
			if r < 0x20 || r == 0x7f {
				return nil, invalid("the key has control characters")
			}
		}
		out = append(out, l)
	}
	if len(out) == 0 {
		return nil, invalid("no public key in that text")
	}
	return out, nil
}
