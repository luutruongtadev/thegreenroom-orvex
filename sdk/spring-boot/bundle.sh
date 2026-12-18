#!/usr/bin/env bash
# Run after mvn clean verify. Package exactly the files tested by the consumer job.
set -euo pipefail
cd "$(dirname "$0")"
name=orvex-spring-boot-starter
version=$(python3 -c 'import xml.etree.ElementTree as E; print(E.parse("pom.xml").findtext("{*}version"))')
dir=target/distribution/io/github/luutruongtadev/$name/$version
mkdir -p "$dir"
cp pom.xml "$dir/$name-$version.pom"
cp target/"$name-$version"{,-sources,-javadoc}.jar "$dir/"
(
  cd "$dir"
  for file in *.jar *.pom; do
    sha1sum "$file" | cut -d' ' -f1 > "$file.sha1"
    sha256sum "$file" | cut -d' ' -f1 > "$file.sha256"
  done
)
(
 cd target/distribution
 zip -q -r "../$name-$version.zip" io
 cd ..
 sha256sum "$name-$version.zip" > "$name-$version.zip.sha256"
)
