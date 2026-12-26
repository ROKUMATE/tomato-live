#!/usr/bin/env bash
# Says who listens on ports 80 and 443, before CI starts the production stack.
#
# On some of GitHub's machines their own outbound-proxy listens on 127.0.0.2:443
# (https://github.com/actions/runner-images/issues/15496). One address is enough to
# keep Docker from publishing the port on all of them. Then, and only then, this
# prints PUBLISH_ON=127.0.0.1: for docker-compose.prod.yml. Anybody else on these
# ports is a failure.
#
#   scripts/ci-ports.sh >>"$GITHUB_ENV"
set -euo pipefail

listeners=$(sudo ss -Hltunp 'sport = :80 or sport = :443')
echo "Listening on 80 and 443: ${listeners:-nobody}" >&2
[ -n "$listeners" ] || exit 0

if others=$(grep -vE ' 127\.0\.0\.2:443 .*"outbound-proxy"' <<<"$listeners"); then
  echo "::error::Port 80 or 443 is taken, and not by GitHub's outbound-proxy: $others" >&2
  exit 1
fi
echo "::notice::GitHub's outbound-proxy holds 127.0.0.2:443, so Caddy is published on 127.0.0.1 only" >&2
echo "PUBLISH_ON=127.0.0.1:"
