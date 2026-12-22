# Sản phẩm Orvex và cách phát hành

Mọi sản phẩm Orvex phát hành cùng một tag `orvex-vX.Y.Z` và cùng phiên bản `X.Y.Z`. Mỗi release có đủ file của **mọi** sản phẩm, kể cả sản phẩm không đổi trong bản đó. Mở một release trên GitHub là thấy toàn bộ file tải về. Ghi chú của release có bảng cho biết file nào thuộc sản phẩm nào.

## Danh sách sản phẩm

| Sản phẩm                                                                                                                  | Mã nguồn                                   | File trong release                                                                                            |
| ------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------ | ------------------------------------------------------------------------------------------------------------- |
| Orvex CLI và engine: engine, Verify, Camunda Analyzer, Modeler và Console, Dev Kit (`orvex dev`), Castwork (`orvex cast`) | `cmd/orvex`, `engine`, `internal`          | `orvex-<os>-<arch>.gz` cho Linux, macOS, Windows trên amd64 và arm64, kèm `SHA256SUMS`                        |
| Engine dạng container image                                                                                               | `Dockerfile`                               | `orvex-engine-linux-amd64-X.Y.Z.tar.gz`, `orvex-engine-linux-arm64-X.Y.Z.tar.gz` (`docker load -i`)           |
| Orvex Dev Kit cho Claude Code ([hướng dẫn](claude-plugin.md))                                                             | `plugin/`                                  | `orvex-plugin-<os>-<arch>-X.Y.Z.zip`                                                                          |
| Castwork cho Claude Code ([Castwork](castwork.md))                                                                        | `castwork-plugin/`                         | `castwork-plugin-<os>-<arch>-X.Y.Z.zip` (binary và bản Node), `castwork-plugin-node-X.Y.Z.zip` (không có exe) |
| Castwork cho Node.js                                                                                                      | `castwork-node/`                           | `castwork-node-X.Y.Z.tgz` (gói npm `@orvex/castwork`)                                                         |
| Spring Boot Starter, test kit và enterprise ([Spring Boot](spring-boot.md))                                               | `sdk/spring-boot/`                         | `orvex-spring-boot-starter-X.Y.Z.zip` (Maven repository)                                                      |
| React embed                                                                                                               | `sdk/react/`                               | `orvex-react-X.Y.Z.tgz` (gói npm `@orvex/react`)                                                              |
| SDK ứng dụng và worker: client TypeScript, Python, Java và worker Python `orvex_worker` ([SDK](../sdk/README.md))         | `sdk/typescript`, `sdk/python`, `sdk/java` | `orvex-sdk-X.Y.Z.zip`                                                                                         |
| GitHub Action Orvex Verify                                                                                                | `.github/actions/orvex-verify`             | Không có file: dùng `uses: luutruongtadev/thegreenroom-orvex/.github/actions/orvex-verify@orvex-vX.Y.Z`       |
| Worker Go                                                                                                                 | `worker/`                                  | Không có file: nằm trong Go module của repo                                                                   |

`RELEASE-SHA256SUMS` là SHA-256 của mọi file trong release. `scripts/release/assets.sh X.Y.Z` liệt kê đúng các file một release phải có.

## Phiên bản

File `VERSION` ở gốc repo giữ phiên bản chung. `scripts/release/version.sh set X.Y.Z` ghi phiên bản đó vào mọi sản phẩm:

- `VERSION`, `plugin/BINARY_VERSION`, `castwork-plugin/BINARY_VERSION`;
- `version` của `plugin/.claude-plugin/plugin.json`, `castwork-plugin/.claude-plugin/plugin.json`, `castwork-node/package.json` (và lockfile) và `sdk/react/package.json`;
- phiên bản của các module Orvex trong mọi `pom.xml` của `sdk/spring-boot`, kể cả khi module này phụ thuộc module kia.

`scripts/release/version.sh check` kiểm tra lại. Workflow phát hành dừng nếu có sản phẩm mang phiên bản khác tag.

## Phát hành một bản

1. Trên nhánh phát hành, chạy `scripts/release/version.sh set X.Y.Z` và ghi mục `## X.Y.Z` vào [CHANGELOG.md](../CHANGELOG.md). Mục này mở đầu ghi chú của release.
2. Chạy `scripts/release/checksums.sh`. Script build 6 binary và Castwork cho Node.js bằng đúng phiên bản Go của workflow (`GO_VERSION` trong `release.yml`, tải qua `GOTOOLCHAIN`), rồi ghi `plugin/SHA256SUMS`, `castwork-plugin/SHA256SUMS` và `castwork-plugin/NODE_SHA256SUMS`. Build tái lập được: cùng mã và cùng Go thì ra cùng file. Chạy bước này **sau mọi thay đổi**, ngay trước khi commit, vì chỉ cần sửa một dòng là checksum đổi.
3. Commit. Tạo tag `orvex-vX.Y.Z` trên **đúng commit đó**. Bản 1.2.0 hỏng vì tag trỏ vào commit trước commit checksum.
4. Push tag. Workflow [`release.yml`](../.github/workflows/release.yml) build mọi sản phẩm, đối chiếu checksum với plugin, chạy test của Castwork cho Node.js trên Linux, Windows và macOS, rồi kiểm tra release có đúng các file của `assets.sh`. Chỉ khi đủ, workflow mới đăng release.
5. Marketplace trên main đọc `BINARY_VERSION` ngay. Nếu main đã mang phiên bản mới trước khi release có file, plugin cài trong khoảng thời gian đó sẽ báo 404 cho tới khi release xong.

Chạy workflow bằng tay (`workflow_dispatch`) để build và kiểm tra mọi sản phẩm mà không đăng. Kết quả nằm trong artifact `release`.

Không còn tag riêng cho từng sản phẩm. `devkit-v*` và `spring-boot-starter-v*` là tag cũ. Workflow `spring-starter.yml` vẫn chạy test của starter và đưa bản lên Maven Central khi chạy bằng tay.
