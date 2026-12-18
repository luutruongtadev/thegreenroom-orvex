#!/usr/bin/env bash
# Run after mvn clean verify. Package exactly the files tested by the consumer job.
set -euo pipefail
cd "$(dirname "$0")"
name=orvex-spring-boot-starter
version=$(python3 -c 'import xml.etree.ElementTree as E; print(E.parse("pom.xml").findtext("{*}version"))')
dist=$(mktemp -d target/spring.XXXXXX)
for module in . test-kit enterprise; do
  artifact=$name
  if [[ $module == test-kit ]]; then artifact=$name-test; fi
  if [[ $module == enterprise ]]; then artifact=orvex-spring-enterprise; fi
  dir=$dist/io/github/luutruongtadev/$artifact/$version
  mkdir -p "$dir"
  cp "$module/pom.xml" "$dir/$artifact-$version.pom"
  cp "$module/target/$artifact-$version"{,-sources,-javadoc}.jar "$dir/"
  (
    cd "$dir"
    for file in *.jar *.pom; do
      sha1sum "$file" | cut -d' ' -f1 > "$file.sha1"
      sha256sum "$file" | cut -d' ' -f1 > "$file.sha256"
    done
  )
done
(
 cd "$dist"
 zip -q -r bundle.zip io
 mv bundle.zip "../$name-$version.zip"
 cd ..
 sha256sum "$name-$version.zip" > "$name-$version.zip.sha256"
)
