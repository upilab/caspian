"""How Caspian is built, released and published: the code behind build.py, export.py, release.py and
publish.py.

The files have five levels, and each uses only files of the levels below it
(tests/test_levels.py checks it):

5. steps: building, publishing
4. parts: changelog, components, sources, signature
3. servers: gitlab, github
2. requests: web
1. common: commands, folders and checksums

The scripts read the command line and use this package. They never use
each other.
"""
