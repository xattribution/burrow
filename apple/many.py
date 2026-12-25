# As many files as people really have: 5000 in one folder, and 400 folders. For test-server.sh.
import os, sys
data, pics = sys.argv[1:]
some = sorted(os.path.join(pics, f) for f in os.listdir(pics) if f.endswith('.jpg')) if os.path.isdir(pics) else []
to = data + '/Photos/Camera uploads/'
os.makedirs(to)
for i in range(1, 5001):
    if some and i % 9:
        os.link(some[i % len(some)], to + 'IMG_%04d.jpg' % i)
    else:
        open(to + 'Note %d.txt' % i, 'w').write('x' * i)
for i in range(1, 401):
    d = data + '/Documents/Archive/Project %d' % i
    os.makedirs(d)
    for n in range(1, 11):
        open(d + '/Report %d.txt' % n, 'w').write('x' * i)
