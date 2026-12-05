/* config.h for building libusb with cgo, in place of the one its configure
 * script writes. Linux's comes from running configure --disable-udev for
 * libusb 1.0.29 on glibc; macOS's from libusb's own Xcode/config.h. */

#define DEFAULT_VISIBILITY __attribute__ ((visibility ("default")))
#define ENABLE_LOGGING 1
#define PLATFORM_POSIX 1
#define PRINTF_FORMAT(a, b) __attribute__ ((__format__ (__printf__, a, b)))
#define HAVE_NFDS_T 1
#define HAVE_SYS_TIME_H 1
#ifndef _GNU_SOURCE
#define _GNU_SOURCE 1
#endif

#if defined(__APPLE__)
#include <AvailabilityMacros.h>
#define HAVE_PTHREAD_THREADID_NP 1
#elif defined(__linux__)
#define HAVE_ASM_TYPES_H 1
#define HAVE_CLOCK_GETTIME 1
#define HAVE_DECL_EFD_CLOEXEC 1
#define HAVE_DECL_EFD_NONBLOCK 1
#define HAVE_DECL_TFD_CLOEXEC 1
#define HAVE_DECL_TFD_NONBLOCK 1
#define HAVE_EVENTFD 1
#define HAVE_PIPE2 1
#define HAVE_PTHREAD_CONDATTR_SETCLOCK 1
#define HAVE_PTHREAD_SETNAME_NP 1
#define HAVE_TIMERFD 1
#endif
