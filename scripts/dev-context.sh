#!/usr/bin/env bash
# Génère une paire contexte valide pour les tests manuels du pilote IAM.
# SECRET : à conserver pour POST /v1/auth/email/verify et l'en-tête
# X-Studysen-Context. HASH : à copier dans POST /v1/auth/email/challenges.
set -euo pipefail

python3 - <<'PY'
import base64
import hashlib
import secrets

raw = secrets.token_bytes(32)
enc = lambda b: base64.urlsafe_b64encode(b).decode().rstrip("=")
print(f"context_secret={enc(raw)}")
print(f"context_hash={enc(hashlib.sha256(raw).digest())}")
PY
