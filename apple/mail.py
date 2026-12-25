# The mail server of the server of the tests: what it is sent stays in a folder, one file for
# each address, the latest last. For test-server.sh.
#   mail.py <port> <folder>
import os, socketserver, sys
port, to = int(sys.argv[1]), sys.argv[2]
os.makedirs(to, exist_ok=True)


class Line(socketserver.StreamRequestHandler):
    def handle(self):
        who = []
        say = lambda s: self.wfile.write(s.encode() + b'\r\n')
        say('220 mail')
        for l in self.rfile:
            c = l.strip().decode()
            if c == 'DATA':
                say('354 go on')
                text = b''
                while (l := self.rfile.readline()) not in (b'.\r\n', b''): text += l
                for w in who:
                    with open(os.path.join(to, os.path.basename(w)), 'ab') as f: f.write(text + b'\n')
                who = []
            elif c.startswith('RCPT TO:'): who.append(c[8:].strip('<> '))
            say('221 bye' if c == 'QUIT' else '250 mail')
            if c == 'QUIT': return


socketserver.ThreadingTCPServer.allow_reuse_address = True
socketserver.ThreadingTCPServer(('127.0.0.1', port), Line).serve_forever()
