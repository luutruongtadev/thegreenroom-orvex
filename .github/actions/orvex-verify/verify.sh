#!/usr/bin/env bash
set -euo pipefail

mkdir -p "$REPORT_DIR"
status=0
"$BINARY" verify -junit "$REPORT_DIR/verify.xml" -html -- "$BEFORE" "$AFTER" "$SUITE" \
  > "$REPORT_DIR/verify.html" 2> "$REPORT_DIR/verify.log" || status=$?

if [[ ! -s "$REPORT_DIR/verify.html" ]]; then
  cat > "$REPORT_DIR/verify.html" <<'HTML'
<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Orvex Verify error</title>
<h1>Orvex Verify could not produce a report</h1>
<p>See verify.log in the same artifact for diagnostics.</p></html>
HTML
fi
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  if (( status == 0 )); then
    echo '### Orvex Verify passed' >> "$GITHUB_STEP_SUMMARY"
  else
    echo '### Orvex Verify failed' >> "$GITHUB_STEP_SUMMARY"
  fi
  echo 'Download the Verify artifact for the HTML report and diagnostics.' >> "$GITHUB_STEP_SUMMARY"
fi
exit "$status"
