// Package security contains ctx-slim's secret protections: detection of
// sensitive files by name and best-effort redaction of secret values in text.
package security

import (
	"path"
	"strings"
)

var sensitiveExts = map[string]bool{
	".pem": true, ".key": true, ".p12": true, ".pfx": true, ".jks": true,
	".keystore": true, ".kdbx": true, ".ppk": true, ".p8": true, ".tfvars": true,
}

var sensitiveNames = map[string]bool{
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
	".netrc": true, ".npmrc": true, ".pypirc": true, ".htpasswd": true,
	".pgpass": true, ".git-credentials": true, ".dockercfg": true,
	".envrc": true, ".secrets": true, "terraform.tfstate": true,
	"terraform.tfstate.backup": true,
}

// "credentials" and "secrets" are only sensitive without an extension or with
// a data-like extension (so internal/secrets/secrets.go is not excluded).
var dataExts = map[string]bool{
	"": true, ".json": true, ".yaml": true, ".yml": true, ".toml": true,
	".ini": true, ".xml": true, ".txt": true, ".csv": true, ".env": true, ".conf": true,
}

var envTemplateSuffixes = []string{".example", ".sample", ".template", ".dist", ".tmpl", ".defaults"}

// IsSensitivePath reports whether the file at rel (slash separated) is very
// likely to contain credentials and must never be read. The second result is a
// short human readable reason that never contains file content.
func IsSensitivePath(rel string) (bool, string) {
	base := strings.ToLower(path.Base(rel))
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)

	if base == ".env" || strings.HasPrefix(base, ".env.") || ext == ".env" {
		for _, s := range envTemplateSuffixes {
			if strings.HasSuffix(base, s) {
				return false, ""
			}
		}
		return true, "environment file"
	}
	if sensitiveNames[base] {
		return true, "credential file"
	}
	if sensitiveExts[ext] {
		return true, "key or certificate store"
	}
	if (stem == "credentials" || stem == "secrets" || stem == "secret") && dataExts[ext] {
		return true, "credentials file"
	}
	return false, ""
}
