// The program inside the app. lib.go in the repository's root is the other side.
#ifndef NETSPLINE_H
#define NETSPLINE_H

#include <stdint.h>

// What a call is told: the answer's head as JSON, a piece of it, how many bytes of it are
// in the file, that it is whole, or why it isn't. Comes on any thread, one at a time for
// each call, and the bytes are gone when the function returns.
enum { NetsplineHead = 1, NetsplineBytes = 2, NetsplineSaved = 3, NetsplineEnd = 4, NetsplineBroke = 5 };
typedef void (*netspline_on)(void *ctx, int64_t call, int32_t what, const void *bytes, int64_t n);

// Keeps this device's key, or forgets it when n is 0. Gives 0 if it couldn't.
typedef int32_t (*netspline_key)(void *ctx, const void *seed, int64_t n);

// NULL, or why it didn't start, for NetsplineFree.
char *NetsplineStart(const char *config, netspline_on on, netspline_key key, void *ctx);
int32_t NetsplineCall(int64_t id, const char *request);
void NetsplineCancel(int64_t id);
void NetsplineSleep(void);
void NetsplineWake(void);
// This device is on another network now. Without that it is noticed late.
void NetsplineMoved(void);
void NetsplineStop(void);
void NetsplineFree(char *s);

#endif
