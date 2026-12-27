#!/usr/bin/env bash
# Teste deploy/backup.sh avec une doublure de podman : export, vérification,
# rotation et copie hors serveur, sans base ni dépôt réels.
set -Eeuo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
mkdir -p "$work/bin"
cat > "$work/bin/podman" <<'STUB'
#!/usr/bin/env bash
echo "podman $*" >> "$CALLS"
case " $* " in
    *" pg_dump "*) [[ ${DUMP_FAIL:-0} == 1 ]] && { echo partiel; exit 1; }; echo "archive" ;;
    *" pg_restore "*) cat > /dev/null; [[ ${LIST_FAIL:-0} == 1 ]] && exit 1 ;;
esac
exit 0
STUB
chmod +x "$work/bin/podman"
export CALLS="$work/calls"
fail() { echo "échec : $*" >&2; exit 1; }
backup() {
    : > "$CALLS"
    PATH="$work/bin:$PATH" STUDYSEN_BACKUP_DIR="$work/backups" STUDYSEN_RESTIC_ENV="$work/restic.env" \
        bash "$root/deploy/backup.sh" > "$work/out" 2>&1
}
dumps() { find "$work/backups" -maxdepth 1 -name 'studysen-*.dump' | wc -l; }

status=0; STUDYSEN_BACKUP_KEEP=0 backup || status=$?
[[ $status == 2 && ! -s $CALLS ]] || fail "rétention invalide acceptée"

backup || fail "première sauvegarde"
[[ $(dumps) == 1 ]] || fail "archive absente"
[[ $(stat -c %a "$work/backups"/studysen-*.dump) == 600 ]] || fail "archive lisible par d'autres"
! grep -q "podman run" "$CALLS" || fail "restic lancé sans configuration"
# pg_hba n'accepte le superutilisateur que par authentification peer.
grep -q "podman exec -u postgres studysen-db pg_dump" "$CALLS" || fail "export hors de l'utilisateur postgres"

status=0; DUMP_FAIL=1 backup || status=$?
[[ $status != 0 && $(dumps) == 1 && -z $(find "$work/backups" -name '*.partial') ]] || fail "export échoué conservé"
status=0; LIST_FAIL=1 backup || status=$?
[[ $status != 0 && $(dumps) == 1 && -z $(find "$work/backups" -name '*.partial') ]] || fail "archive illisible conservée"

# Rotation : seules les plus récentes restent. Les noms sont à la seconde.
for stamp in 20260101T000000Z 20260102T000000Z 20260103T000000Z; do : > "$work/backups/studysen-$stamp.dump"; done
sleep 1
STUDYSEN_BACKUP_KEEP=2 backup || fail "rotation"
[[ $(dumps) == 2 && -z $(find "$work/backups" -name 'studysen-202601*') ]] || fail "rotation incorrecte"

# Copie hors serveur : sauvegarde de la nouvelle archive puis rétention.
echo "RESTIC_REPOSITORY=s3:exemple" > "$work/restic.env"
backup || fail "copie hors serveur"
grep -q "podman run --rm --env-file $work/restic.env .* backup --tag studysen /backups/studysen-" "$CALLS" || fail "restic backup absent"
grep -q "forget --tag studysen --keep-daily 7 --keep-weekly 4 --keep-monthly 12 --prune" "$CALLS" || fail "rétention restic absente"

echo "Sauvegarde : 6 scénarios réussis"
