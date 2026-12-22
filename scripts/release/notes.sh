#!/usr/bin/env bash
# The notes of release orvex-vX.Y.Z: which file is which product.
#   scripts/release/notes.sh 1.3.0 OWNER/REPO
set -euo pipefail
v=${1:?version}
repo=${2:-luutruongtadev/thegreenroom-orvex}
docs="https://github.com/$repo/blob/orvex-v$v/docs"
# What changed comes first, with links that work outside the repository.
awk -v h="## $v" '$0 == h {on=1; next} /^## / {on=0} on' "$(dirname "$0")/../../CHANGELOG.md" |
  sed "s#](docs/#]($docs/#g"
echo
cat <<MD
Mọi sản phẩm Orvex phát hành cùng tag \`orvex-v$v\` và cùng phiên bản $v, kể cả sản phẩm không đổi trong bản này. \`RELEASE-SHA256SUMS\` là SHA-256 của mọi file dưới đây. \`SHA256SUMS\` là SHA-256 của các binary \`orvex\` sau khi giải nén, đúng như plugin kiểm tra.

| Sản phẩm | File | Dùng khi |
| --- | --- | --- |
| Orvex CLI và engine (\`orvex\`: engine, Verify, Camunda Analyzer, Modeler và Console, Dev Kit, Castwork) | \`orvex-<os>-<arch>.gz\` cho Linux, macOS, Windows, amd64 và arm64 | Chạy engine, \`orvex verify\`, \`orvex analyze\`, \`orvex dev\`, \`orvex cast\`. Giải nén bằng \`gunzip\`. [README](https://github.com/$repo/blob/orvex-v$v/README.md) |
| Engine dạng container image | \`orvex-engine-linux-<arch>-$v.tar.gz\` | \`docker load -i\` rồi chạy image \`orvex-engine:$v\`. [Vận hành]($docs/operations.md) |
| Orvex Dev Kit cho Claude Code | \`orvex-plugin-<os>-<arch>-$v.zip\` | Cài plugin \`orvex\` không cần mạng. [Hướng dẫn]($docs/claude-plugin.md) |
| Castwork cho Claude Code | \`castwork-plugin-<os>-<arch>-$v.zip\` | Plugin \`castwork\` có binary, tự chuyển sang Node.js khi binary bị chặn. [Castwork]($docs/castwork.md) |
| Castwork cho Claude Code, không có file exe | \`castwork-plugin-node-$v.zip\` | Máy chặn file exe: plugin chạy Castwork trên Node.js 22.16+. |
| Castwork cho Node.js | \`castwork-node-$v.tgz\` | Gói npm: \`npm install -g ./castwork-node-$v.tgz\`, rồi \`castwork cast init\`. |
| Spring Boot Starter | \`orvex-spring-boot-starter-$v.zip\` | Maven repository với starter, test kit và enterprise (JAR, POM, sources, Javadoc). [Spring Boot]($docs/spring-boot.md) |
| React embed | \`orvex-react-$v.tgz\` | Gói npm \`@orvex/react\`: \`npm install ./orvex-react-$v.tgz\`. |
| SDK ứng dụng và worker | \`orvex-sdk-$v.zip\` | Client TypeScript, Python, Java và worker Python \`orvex_worker\`. [SDK](https://github.com/$repo/blob/orvex-v$v/sdk/README.md) |

GitHub Action Orvex Verify dùng cùng tag: \`uses: $repo/.github/actions/orvex-verify@orvex-v$v\`. Worker Go nằm trong module của repo, thư mục \`worker/\`.
MD
