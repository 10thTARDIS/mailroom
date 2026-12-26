cd /src
go test -tags integration -count=1 -run 'Webhook|RLSCrossUser' ./internal/api >/tmp/o 2>&1 && echo "BASE ok" || { echo "BASE red"; grep -- "--- FAIL\|_test.go" /tmp/o; }
for d in mut/[0-9]*; do p=$(cat $d/path); cp $p /tmp/keep; cp $d/file $p
if go test -tags integration -count=1 -run 'Webhook|RLSCrossUser' ./internal/api >/tmp/o 2>&1; then echo "$d SURVIVED"; else echo "$d red: $(grep -m2 -- "--- FAIL\|^internal.*go:\|panic" /tmp/o | tr '\n' ' ')"; fi
cp /tmp/keep $p; done
