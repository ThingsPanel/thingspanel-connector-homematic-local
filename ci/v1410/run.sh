#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
# Do not run on a workstation. This job uses a disposable GitHub-hosted runner.
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_OS:-}" == Linux && "${RUNNER_ARCH:-}" == X64 ]]
[[ "$(id -u)" == 0 ]]
[[ "$TP819_PROJECT" =~ ^tp819-ci-[0-9]+-[0-9]+$ ]]
[[ "$TP819_LAB_DIR" == "$RUNNER_TEMP/$TP819_PROJECT/stack" && "$TP819_EVIDENCE" == "$RUNNER_TEMP/$TP819_PROJECT/evidence" ]]
REPO=$(pwd -P)
CI="$REPO/ci/v1410"
BASE=$(dirname "$TP819_LAB_DIR")
mkdir -m 700 -p "$TP819_LAB_DIR" "$TP819_EVIDENCE" "$BASE/private"
# Only fixed stage statements and validated identifiers reach the uploaded artifact.
E="$TP819_EVIDENCE/acceptance.txt"
: > "$E"
STAGE=initialization
note(){ printf '%s\n' "$*" | tee -a "$E"; }
step(){ STAGE="$1"; shift; note "START $STAGE"; "$@" > "$BASE/private/$STAGE.log" 2>&1; note "PASS $STAGE"; }
finish(){
  rc=$?; set +e
  if ((rc)); then note "FAIL $STAGE exit=$rc (private logs withheld; no later acceptance gates claimed)"; fi
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    if [[ "$STAGE" == start-official-stack ]]; then
      (cd "$TP819_LAB_DIR" && python3 - <<'PYDIAG'
import subprocess,re
# Classify only fixed error categories. Do not echo log lines or payloads.
for service in ('broker-owner','notification-core','notification-smtp','notification-gateway','encore-api','backend','mosquitto','thingsvis-studio'):
 p=subprocess.run(['docker','compose','logs','--no-color','--tail','100',service],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True,timeout=12)
 for category,pattern in [('file-permission-denied',r'permission denied|operation not permitted'),('file-missing',r'no such file or directory'),('db-auth-failure',r'password authentication failed'),('connection-refused',r'connection refused'),('tls-error',r'x509:|tls:')]:
  if re.search(pattern,p.stdout,re.I): print(f'DIAG {service} {category}')
PYDIAG
      ) 2>/dev/null >> "$E" || true
    fi
    (cd "$TP819_LAB_DIR" && docker compose ps --format '{{.Service}} {{.State}} {{.Health}}') 2>/dev/null >> "$E"
  fi
  # Runner is ephemeral; stopping only this uniquely named disposable stack.
  docker rm -f "$TP819_PROJECT-simulator" > /dev/null 2>&1 || true
  docker rm -f "tp-agent-$TP819_PROJECT" > /dev/null 2>&1 || true
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    (cd "$TP819_LAB_DIR" && docker compose down --volumes --remove-orphans) > /dev/null 2>&1 || true
  fi
  rm -rf -- "$BASE/private" "$TP819_LAB_DIR"
  exit "$rc"
}
trap finish EXIT
note "P019 real platform acceptance: Linux x86_64 GitHub-hosted Docker Engine, no registry/market publication, synthetic fixtures only"
note "source $(git rev-parse HEAD)"
MODEL="${TP819_P019_MONITOR_MODEL:-baseline}"
case "$MODEL" in
 baseline) ;;
 hm-es-pmsw1-pl)
   [[ "$GITHUB_REPOSITORY" == 'ThingsPanel/thingspanel-connector-homematic-local' && "${TP819_CANDIDATE_REF:-}" == 'ghcr.io/thingspanel/thingspanel-connector-homematic-local@sha256:bb76a8e0b90f566832c57bf357c4e62d208333c63c682bdf481888021ad66137' && "${TP819_CANDIDATE_CONFIG:-}" == 'sha256:9ed8de5f732821172cd67545b536ec935bc93c3810b1cc25045a7ba0ac09166b' ]]
   note 'P019 HM-ES-PMSw1-Pl monitor-only exact original 1.0.2 package; channel2 meter and channel1 state';;
 *) exit 2;;
esac
export TP819_P019_MONITOR_MODEL="$MODEL"
note "installer v1.4.10 commit a2c8b50b8caea78b704056494ee2a0445151c03b (frontend 1.4.10; backend/encore/broker 1.4.9)"
# codeload gzip bytes can differ across regions; verify the actual immutable Git
# object and release tag, then archive just the verified tree.
STAGE=release-source
git init -q "$BASE/private/installer-source"
git -C "$BASE/private/installer-source" remote add origin https://github.com/ThingsPanel/thingspanel-installer.git
step fetch-official-release git -C "$BASE/private/installer-source" fetch --depth=1 origin refs/tags/v1.4.10
STAGE=release-commit
actual=$(git -C "$BASE/private/installer-source" rev-parse 'FETCH_HEAD^{commit}')
[[ "$actual" == 'a2c8b50b8caea78b704056494ee2a0445151c03b' ]]
git -C "$BASE/private/installer-source" archive --format=tar "$actual" | tar -xf - -C "$TP819_LAB_DIR"
note "PASS pinned release tag/commit $actual"
cd "$TP819_LAB_DIR"
step prepare-isolated-stack python3 "$CI/prepare_stack.py" "$PWD"
step native-prepare python3 config/native/prepare.py
# Rendered Compose includes credentials, never write it into evidence.
STAGE=compose-isolation
python3 - <<'PY' > "$BASE/private/compose-isolation.log" 2>&1
import json,subprocess
x=json.loads(subprocess.check_output(['docker','compose','config','--format','json']))
assert not x['services']['postgres'].get('ports') and not x['services']['redis'].get('ports')
for service in x['services'].values():
 for p in service.get('ports',[]): assert p.get('host_ip')=='127.0.0.1'
assert x['networks']['thingspanel_network']['ipam']['config'][0]['subnet']=='172.31.219.0/24'
PY
note 'PASS Compose isolation (loopback only; private DB/Redis/network)'
STAGE=native-private-file-ownership
python3 - <<'PYOWN' > "$BASE/private/native-private-file-ownership.log" 2>&1
import pathlib, stat
root=pathlib.Path('config/native')
b=root/'broker'
s=b.stat()
assert s.st_uid==0 and s.st_gid==1883 and stat.S_IMODE(s.st_mode)==0o750
for name in ('owner.pem','plugin-token','services.json','owner-tokens.json'):
 s=(b/name).stat()
 assert (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))==(1883,1883,0o440), name
for p in [*root.glob('notification-*.pem'),root/'internal.key']:
 s=p.stat()
 assert s.st_uid==0 and stat.S_IMODE(s.st_mode)==0o600,p.name
PYOWN
note 'PASS native Linux private file ownership (broker 1883:1883; root-only notification identities)'
step pull-official-images docker compose pull
step native-bootstrap python3 config/native/prepare.py --bootstrap
step start-official-stack docker compose up -d --pull never --wait --wait-timeout 360
step verify-official-platform python3 config/native/prepare.py --verify
STAGE=platform-version
python3 - <<'PY' > "$BASE/private/platform-version.log" 2>&1
import json,urllib.request
p='http://127.0.0.1:58140'
op=urllib.request.build_opener(urllib.request.ProxyHandler({}))
with op.open(p+'/api/v1/sys_version',timeout=15) as r: v=json.load(r)
assert v.get('data',v).get('version')=='v1.4.9'
with op.open(p+'/automation-core/v1/health',timeout=15) as r: h=json.load(r)
assert h['status']=='ok' and h['database']=='ok'
PY
note 'PASS actual platform Web/native APIs, scheduler, notification authentication, backend API v1.4.9'
if [[ "$MODEL" == hm-es-pmsw1-pl ]]; then
  step activate-original-signed-default python3 "$CI/legacy_original.py" activate
  grep -Fx 'PASS original stock default signed catalog Agent and target image absent before install' "$BASE/private/activate-original-signed-default.log" >> "$E"
  for _ in {1..12}; do
    status=$(python3 tools/scope_sync.py ensure --stack-dir "$PWD" --state-dir "$PWD/.tp-agent" --interval 5)
    case "$status" in started|running) break;; busy) sleep 5;; *) exit 1;; esac
  done
  [[ "$status" == started || "$status" == running ]]
  note 'PASS official scope watcher started for original raw installation'
else
# Validate the exact official AMD64 Agent binary against the signed release catalog, not a patched candidate.
mkdir -m 700 "$BASE/private/trust" "$BASE/private/catalog"
STAGE=official-agent-verification
python3 - <<'PY' > "$BASE/private/trust-material.log" 2>&1
import pathlib,sys
sys.path.insert(0,str(pathlib.Path('config/native').resolve()))
import update
p=pathlib.Path('../private/trust/official.pem').resolve(); p.write_bytes(update.PLUGIN_TRUST_PEM)
PY
OFFICIAL_CATALOG="$PWD/plugins/connectors/catalog-linux-amd64.json"
step official-signed-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/official.pem" --catalog "$OFFICIAL_CATALOG"
STAGE=official-catalog-pin
python3 - "$OFFICIAL_CATALOG" <<'PY' > "$BASE/private/catalog-pin.log" 2>&1
import json,sys
c=json.load(open(sys.argv[1])); assert c['release_tag']=='plugin-connectors-v1.0.2' and c['target_platform']=='linux/amd64'
assert c['agent_sha256']=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
PY
step official-agent-download curl --proto '=https' --tlsv1.2 -fLsS --retry 3 --max-time 180 'https://github.com/ThingsPanel/thingspanel-installer/releases/download/plugin-connectors-v1.0.2/tp-agent-linux-amd64' -o "$BASE/private/tp-agent-linux-amd64"
STAGE=official-agent-checksum
printf '%s  %s\n' 'baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656' "$BASE/private/tp-agent-linux-amd64" | sha256sum -c --status
chmod 700 "$BASE/private/tp-agent-linux-amd64"
note 'PASS official unmodified linux/amd64 Agent SHA256 baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656 (release plugin-connectors-v1.0.2; architecture-specific binary, no embedded VCS revision)'
# Build only a local image. No login, push, registry publication, or marketplace calls.
# Create a runner-only TLS trust root and IP-SAN leaf. The root private key
# never enters either container or build context; the leaf key is read-only
# accessible to the isolated fixture UID. No certificate bypass is permitted.
mkdir -m700 "$BASE/private/tls" "$BASE/private/tls-image"
step fixture-ca openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=TP819 synthetic-only CA' -addext 'basicConstraints=critical,CA:TRUE' -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout "$BASE/private/tls/ca-key.pem" -out "$BASE/private/tls-image/ca.crt"
step fixture-leaf-request openssl req -new -newkey rsa:2048 -nodes -subj '/CN=172.31.219.240' -keyout "$BASE/private/tls/leaf-key.pem" -out "$BASE/private/tls/leaf.csr"
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature,keyEncipherment' 'extendedKeyUsage=serverAuth' 'subjectAltName=IP:172.31.219.240' > "$BASE/private/tls/leaf-ext.cnf"
step fixture-leaf openssl x509 -req -in "$BASE/private/tls/leaf.csr" -CA "$BASE/private/tls-image/ca.crt" -CAkey "$BASE/private/tls/ca-key.pem" -set_serial 1 -days 1 -extfile "$BASE/private/tls/leaf-ext.cnf" -out "$BASE/private/tls/leaf.pem"
step fixture-cert-check openssl verify -CAfile "$BASE/private/tls-image/ca.crt" -verify_ip 172.31.219.240 "$BASE/private/tls/leaf.pem"
chown 0:65534 "$BASE/private/tls/leaf-key.pem"
chmod 640 "$BASE/private/tls/leaf-key.pem"
chmod 644 "$BASE/private/tls/leaf.pem" "$BASE/private/tls-image/ca.crt"
# Exact package candidate mode pulls only a root-approved immutable registry
# digest and validates actual AMD64 config. Test CA is a derived fixture layer,
# never the release image. Source-only mode remains available for development.
if [[ -n "${TP819_CANDIDATE_REF:-}" || -n "${TP819_CANDIDATE_CONFIG:-}" ]]; then
  [[ "$TP819_CANDIDATE_REF" =~ ^ghcr\.io/thingspanel/thingspanel-connector-homematic-local@sha256:[0-9a-f]{64}$ ]]
  [[ "$TP819_CANDIDATE_CONFIG" =~ ^sha256:[0-9a-f]{64}$ ]]
  step pull-exact-control-candidate docker pull --platform linux/amd64 "$TP819_CANDIDATE_REF"
  STAGE=verify-exact-control-candidate
  [[ "$(docker image inspect "$TP819_CANDIDATE_REF" --format '{{.Id}}')" == "$TP819_CANDIDATE_CONFIG" ]]
  [[ "$(docker image inspect "$TP819_CANDIDATE_REF" --format '{{.Os}}/{{.Architecture}}')" == linux/amd64 ]]
  docker tag "$TP819_CANDIDATE_REF" "$TP819_PROJECT-p019:base"
  note "PASS immutable packaged control candidate $TP819_CANDIDATE_REF exact config $TP819_CANDIDATE_CONFIG (test-only CA derivative follows)"
else
  step build-local-image docker build --platform linux/amd64 -t "$TP819_PROJECT-p019:base" "$REPO"
fi
STAGE=base-app-proof
BASE_CID=$(docker create "$TP819_PROJECT-p019:base")
[[ "$BASE_CID" =~ ^[0-9a-f]{64}$ ]]
docker cp "$BASE_CID:/app" "$BASE/private/base-app.bin"
docker rm "$BASE_CID" >/dev/null

# Only the public fixture CA is added as a disposable test layer. The production
# Dockerfile and candidate control logic retain normal system trust.
cat > "$BASE/private/tls-image/Dockerfile" <<DOCKER
FROM $TP819_PROJECT-p019:base
USER root
COPY ca.crt /usr/local/share/ca-certificates/tp819-fixture.crt
RUN update-ca-certificates
USER 65534:65534
DOCKER
step build-test-ca-layer docker build --platform linux/amd64 -t "$TP819_PROJECT-p019:local" "$BASE/private/tls-image"
# Verify test CA addition does not rebuild or replace the vendor app.
STAGE=verify-test-ca-app-identity
CA_CID=$(docker create "$TP819_PROJECT-p019:local")
[[ "$CA_CID" =~ ^[0-9a-f]{64}$ ]]
docker cp "$CA_CID:/app" "$BASE/private/ca-app.bin"
docker rm "$CA_CID" >/dev/null
cmp "$BASE/private/base-app.bin" "$BASE/private/ca-app.bin"
APP_SHA=$(sha256sum "$BASE/private/base-app.bin" | awk '{print $1}')
[[ "$APP_SHA" =~ ^[0-9a-f]{64}$ ]]
note "PASS fixture CA derived image retains exact base app SHA256 $APP_SHA; not release image"
STAGE=image-policy
IMAGE=$(docker image inspect "$TP819_PROJECT-p019:local" --format '{{.Id}}')
[[ "$IMAGE" =~ ^sha256:[0-9a-f]{64}$ ]]
python3 - "$IMAGE" <<'PY' > "$BASE/private/image-policy.log" 2>&1
import json,subprocess,sys
x=json.loads(subprocess.check_output(['docker','image','inspect',sys.argv[1]]))[0]; assert x['Os']=='linux' and x['Architecture']=='amd64'
c=x['Config']; assert not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild') and c['User']=='65534:65534'
PY
note "PASS disposable local test-CA-layer image $IMAGE linux/amd64; UID 65534; no labels/volumes/onbuild; not release image"
# Signed operator catalog with a unique key for this disposable runner only.
step lab-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/trust/lab-only-key.pem"
step lab-public-root openssl pkey -in "$BASE/private/trust/lab-only-key.pem" -pubout -out "$BASE/private/trust/lab-only-root.pem"
python3 - "$CI/catalog-entry.json" "$BASE/private/catalog-entry.json" "$IMAGE" <<'PY'
import json,sys
p=json.load(open(sys.argv[1])); p['image_id']=sys.argv[3]; json.dump(p,open(sys.argv[2],'w'))
PY
step lab-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/trust/lab-only-key.pem" --out "$BASE/private/catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/catalog-entry.json"
step lab-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/lab-only-root.pem" --catalog "$BASE/private/catalog/plugin-catalog.json"
fi
# Simulator has no exposed port; P019's egress allowlist is this one /32 fixture.
step build-simulator env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$REPO" build -trimpath -o "$BASE/private/simulator" ./cmd/labsim
chmod 755 "$BASE/private/simulator"
mkdir -m755 "$BASE/private/fixture-state"
printf '%s\n' '{"phase":"baseline"}' > "$BASE/private/fixture-state/state.json"
chmod 644 "$BASE/private/fixture-state/state.json"
mkdir -m750 "$BASE/private/control-state"
chown 65534:65534 "$BASE/private/control-state"
if [[ "$MODEL" == hm-es-pmsw1-pl ]]; then
  step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" --mount "type=bind,source=$BASE/private/fixture-state,target=/fixture,readonly" --env "TP819_P019_MONITOR_MODEL=$MODEL" --env P019_LAB_STATE=/fixture/state.json --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
else
step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" --mount "type=bind,source=$BASE/private/fixture-state,target=/fixture,readonly" --mount "type=bind,source=$BASE/private/tls/leaf.pem,target=/fixture-leaf.pem,readonly" --mount "type=bind,source=$BASE/private/tls/leaf-key.pem,target=/fixture-key.pem,readonly" --mount "type=bind,source=$BASE/private/control-state,target=/control-state" --env "TP819_P019_MONITOR_MODEL=$MODEL" --env P019_LAB_STATE=/fixture/state.json --env P019_CONTROL_STATE=/control-state/result.json --env P019_CONTROL_CERT=/fixture-leaf.pem --env P019_CONTROL_KEY=/fixture-key.pem --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
step start-official-agent python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/catalog/plugin-catalog.json" --trust-root "$BASE/private/trust/lab-only-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
fi
STAGE=actual-install
# Capture only fixed, non-secret install fields even on a failing activation.
set +e
python3 "$CI/lab_install_p019.py" > "$BASE/private/install.log" 2>&1
install_rc=$?
set -e
python3 "$CI/install_evidence.py" "$BASE/private/install.log" >> "$E"
python3 "$CI/activation_evidence.py" >> "$E"
if ((install_rc)); then exit "$install_rc"; fi
note 'PASS official API install state enabled; not merely a health probe'
if [[ "$MODEL" == hm-es-pmsw1-pl ]]; then
  step exact-original-running python3 "$CI/legacy_original.py" running
  grep -Fx 'PASS original on-demand 1.0.2 exact image app notices archive rootless health and no CA changes' "$BASE/private/exact-original-running.log" >> "$E"
  step stop-scope-watcher python3 tools/scope_sync.py stop --state-dir "$PWD/.tp-agent"

fi
# Previous isolated observer saw no traffic although monitoring passed; it is
# not a reliable gate. Real authenticated managed SDK binding and fresh
# post-scope monitoring precede an authorized synthetic-only native command.
step offline-managed-sdk-filter-regressions env PYTHONPATH="$CI" python3 -m unittest -v test_control_sdk_readiness
step actual-tenant-discovery-bind python3 "$CI/p019_bind.py"
step refresh-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
if [[ "$MODEL" == baseline ]]; then
python3 - "$BASE/private/post-scope-time.json" <<'PYTIME'
import json,sys,time
with open(sys.argv[1],'w') as out:json.dump({'time':time.time()},out)
PYTIME
STAGE=actual-control
set +e
python3 "$CI/control_acceptance.py" > "$BASE/private/control.log" 2>&1
control_rc=$?
set -e
grep -E '^PASS CONTROL (bound device discovery|initial physical monitor current and online|exact authenticated managed SDK binding|two fresh post-scope monitor samples|cross-tenant submission denied|set_power on durable receipt and output readback|set_power off durable receipt and output readback|cross-tenant receipt hidden|unknown field or non-boolean command denied|revoked device command denied|unbound device discovery)$' "$BASE/private/control.log" >> "$E" || true
python3 "$CI/control_evidence.py" >> "$E" || true
grep -E '^DIAG CONTROL sdk-read (parsed|runtime-env-unavailable|runtime-identity-unavailable|http-read-unavailable|response-size-invalid|parser-rejected|exec-unavailable|exec-timeout|malformed-filter-output|container-unavailable)$|^DIAG CONTROL sdk CONTROL sdk_list=(true|false) one_binding=(true|false) device_identity=(true|false) active=(true|false) credential_present=(true|false) origin_match=(true|false) protocol_identity=(true|false) optin_expected=(true|false)$|^DIAG CONTROL broker grant unobserved; authorized synthetic native receipt is decisive$' "$BASE/private/control.log" >> "$E" || true
grep -E '^FAIL_GATE CONTROL (exact authenticated managed SDK binding|two fresh post-scope monitor samples|managed binding unavailable before command)$' "$BASE/private/control.log" >> "$E" || true
grep -E '^DIAG CONTROL receipt (device_reported_failure|device_failed|expired|failed|fenced|publish_failed) reason=(device_ack_timeout|dispatch_auth_rejected|expired_before_dispatch|route_changed|config_changed|ancestry_changed|broker_publication_unknown|other)$' "$BASE/private/control.log" >> "$E" || true
if ((control_rc)); then exit "$control_rc"; fi
note 'PASS actual-control: stock platform durable command receipt plus separate synthetic output readback (not physical hardware)'
fi
STAGE=actual-readback-unbind
set +e
python3 "$CI/readback.py" > "$BASE/private/readback.log" 2>&1
readback_rc=$?
set -e
# Accept only the exact, fixed test-gate lines; no raw API payloads or tracebacks.
grep -E '^PASS (GRID|PLUG) (bound device discovery|exact (recovery )?current values through tenant API|exact (recovery )?history data through tenant API|online (after recovery )?through tenant API|unbound device discovery|normal plugin disable|(missing|fault) no new measurements)$' "$BASE/private/readback.log" >> "$E" || true
if ((readback_rc)); then exit "$readback_rc"; fi
note 'PASS actual-readback-unbind'
if [[ "$MODEL" == hm-es-pmsw1-pl ]]; then
 grep -Fx 'PASS PLUG missing no new measurements' "$BASE/private/readback.log" >/dev/null
 grep -Fx 'PASS PLUG fault no new measurements' "$BASE/private/readback.log" >/dev/null
 note 'PASS HM-ES-PMSw1-Pl synthetic monitoring only; real tenant current history missing and fault recovery online unbind; no physical hardware or control'
else
 note 'PASS both CCU meter profiles: real tenant discovery and device binding, current & history data, online status, unbind verified'
 note 'PASS PLATFORM ACCEPTANCE (synthetic monitoring and control; test CA layer); physical hardware and formal release NOT tested'
fi
