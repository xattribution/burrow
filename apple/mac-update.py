#!/usr/bin/env python3
"""An update from a published Mac app to this one keeps the sign-in, the folders and the drive.

    apple/mac-update.py <published Netspline.app> <new Netspline.app> <burrow-connect> [work folder]

Both run with a home folder of their own, against a sign-in server on this Mac, so nothing
of the person whose Mac it is gets touched, except what the new app keeps
in the settings of com.netspline.desktop: without the app on this Mac, delete those after. Works over SSH: the new app starts hidden there.
"""
import http.cookiejar, json, os, re, shutil, subprocess, sys, time, urllib.parse, urllib.request

old, new, connect = (os.path.abspath(p) for p in sys.argv[1:4])
work = os.path.abspath(sys.argv[4] if len(sys.argv) > 4 else os.path.join(os.path.dirname(__file__), 'build/mac-update'))
home, port = work + '/home', 48830
server = f'http://127.0.0.1:{port}'
shutil.rmtree(work, ignore_errors=True)
for d in ('Documents/Taxes', 'Pictures', 'Desktop', 'Downloads', 'Library'):
    os.makedirs(f'{home}/{d}')
open(home + '/Documents/note.txt', 'w').write('note')
env = {**os.environ, 'HOME': home, 'CFFIXED_USER_HOME': home}
running = []


class App:
    """The program as the app holds it: over its input and output, then over loopback."""

    def __init__(self, app):
        self.p = subprocess.Popen([app + '/Contents/MacOS/netspline-node', 'app', '--shell'], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=open(work + '/log', 'a'), env=env, text=True)
        running.append(self.p)
        url = json.loads(self.p.stdout.readline())['url']
        self.web = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.web.open(url).read()
        self.at = '{0.scheme}://{0.netloc}'.format(urllib.parse.urlsplit(url))

    def __call__(self, method, path, body=None):
        r = urllib.request.Request(self.at + path, method=method, data=None if body is None else json.dumps(body).encode(), headers={'X-Burrow': '1', 'Content-Type': 'application/json', 'Origin': self.at})
        try:
            return json.loads(self.web.open(r, timeout=60).read() or b'{}')
        except urllib.error.HTTPError as e:
            raise SystemExit(f'{method} {path}: {e.read().decode()}')

    def state(self): return self('GET', '/api/app/state')

    def end(self):
        self.p.stdin.close()
        self.p.wait(20)


def until(what, f, seconds=40):
    for _ in range(seconds * 4):
        v = f()
        if v: return v
        time.sleep(0.25)
    raise SystemExit('never happened: ' + what)


def known(s):
    return {'email': s['account']['email'], 'device': s['device'], 'folders': sorted((f['name'], f['path'], f['ok']) for f in s['folders']), 'devices': [d['id'] for d in s['devices']], 'drive': s['drive']['on'], 'phase': s['phase'], 'server': s['server']['address']}


try:
    running.append(subprocess.Popen([connect], env={**env, 'BURROW_CONNECT_DEV': '1', 'BURROW_CONNECT_HTTP_ADDR': f'127.0.0.1:{port}', 'BURROW_CONNECT_DATA': work, 'BURROW_CONNECT_STUN_ADDR': '127.0.0.1:0'}, stdout=open(work + '/connect.log', 'w'), stderr=subprocess.STDOUT))
    time.sleep(2)
    a = App(old)
    print('published:', a.state()['version'])
    a('PUT', '/api/app/server', {'address': server})
    page = a('POST', '/api/app/signin', {'provider': 'dev'})['url']
    person = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
    r = person.open(page)
    html = r.read().decode()
    form = re.search(r'<form method="post" action="([^"]*)"', html).group(1).replace('&amp;', '&')
    fields = re.findall(r'<input type="hidden" name="([^"]*)" value="([^"]*)"', html)
    person.open(urllib.parse.urljoin(r.url, form), urllib.parse.urlencode(fields).encode()).read()
    until('signed in', lambda: a.state()['phase'] == 'ready')
    for f in ('Documents', 'Pictures'):
        a('POST', '/api/app/folders', {'path': f'{home}/{f}'})
    a('POST', '/api/app/drive', {'on': True})
    a('PATCH', '/api/app/device', {'name': 'Studio Mac'})
    before = known(a.state())
    a.end()
    print('before:', json.dumps(before))

    app = subprocess.Popen([new + '/Contents/MacOS/Netspline', '--hidden'], env=env, stdout=open(work + '/app.log', 'w'), stderr=subprocess.STDOUT)
    running.append(app)
    run = home + '/Library/Application Support/Netspline/app.json'
    until('the new app started its program', lambda: os.path.exists(run))
    pid = json.load(open(run))['pid']
    b = App(new)  # only asks the one that runs
    after = until('the same again', lambda: (lambda s: s if s['drive'] == before['drive'] else None)(known(b.state())))
    print('new:', b.state()['version'])
    print('after: ', json.dumps(after))
    listed = b('GET', f"/api/peer/{before['device']['id']}/api/ls?path=Documents")
    same = before == after and {'note.txt', 'Taxes'} <= {e['path'].split('/')[-1] for e in listed['entries']}
    b.end()
    app.terminate()
    app.wait(20)

    def gone():
        try: os.kill(pid, 0)
        except ProcessLookupError: return True
    until('its program ends with it', gone)
    until('the drive is gone', lambda: not os.path.ismount(home + '/Netspline'))
    print('ok, everything is kept' if same else 'WRONG, something is lost')
    sys.exit(not same)
finally:
    for p in running:
        if p.poll() is None: p.terminate()
