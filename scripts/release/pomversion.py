"""Read or set the versions of the Orvex modules in a pom.xml: the module's
own version when it is an Orvex module, and every dependency on one.
   pomversion.py FILE          prints each such version
   pomversion.py FILE X.Y.Z    sets each to X.Y.Z
"""
import re
import sys

ORVEX = re.compile(
    r"(<artifactId>orvex-[a-z0-9-]+</artifactId>\s*(?:<(?!version)[^>]+>[^<]*</[^>]+>\s*)*?<version>)([^<]*)(</version>)"
)

path = sys.argv[1]
text = open(path).read()
# The parent, Spring Boot's, keeps its own version.
parent = re.search(r"<parent>.*?</parent>", text, re.S)
head, body = (text[: parent.end()], text[parent.end():]) if parent else ("", text)
if len(sys.argv) == 2:
    for m in ORVEX.finditer(body):
        print(m.group(2))
else:
    version = sys.argv[2]
    open(path, "w").write(head + ORVEX.sub(lambda m: m.group(1) + version + m.group(3), body))
