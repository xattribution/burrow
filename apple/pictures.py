# Gives the pictures of a test their names. For tour.sh and more.sh.
import json, os, re, sys
d = sys.argv[1]
for t in json.load(open(d + '/new/manifest.json')):
    for a in t['attachments']:
        n = a['suggestedHumanReadableName'].rsplit('_', 2)[0]
        if re.match(r'(\w+ )?\d+ [a-z]', n):
            os.replace(d + '/new/' + a['exportedFileName'], d + '/' + n + '.png')
