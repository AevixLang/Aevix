#if !defined(_WIN32)
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>

enum { FIFO_SLOTS=16, FIFO_PATH_LIMIT=4096, FIFO_CHUNK_LIMIT=65536 };
enum { FIFO_BAD=-2, FIFO_OS=-3, FIFO_FULL=-4, FIFO_NOT_FIFO=-5 };
enum { FIFO_WAITING=-1, FIFO_EOF=0 };
enum { FIFO_READABLE=1, FIFO_HANGUP=2 };
struct fifo_slot { int fd; int32_t id; int status; };
static struct fifo_slot fifo_slots[FIFO_SLOTS];
static int32_t fifo_next;
static int fifo_cleanup_registered;

static struct fifo_slot* fifo_find(int32_t id) {
    if (id<=0) return NULL;
    for (unsigned i=0;i<FIFO_SLOTS;++i) {
        if (fifo_slots[i].id==id) return &fifo_slots[i];
    }
    return NULL;
}
static void fifo_cleanup(void) {
    for (unsigned i=0;i<FIFO_SLOTS;++i) if (fifo_slots[i].id) {
        int fd=fifo_slots[i].fd;
        fifo_slots[i]=(struct fifo_slot){0};
        (void)close(fd);
    }
}
static int32_t fifo_open_owned(const unsigned char* data, int size) {
    if (!data || size<1 || size>=FIFO_PATH_LIMIT || memchr(data,0,(size_t)size)) return FIFO_BAD;
    struct fifo_slot* free_slot=NULL;
    for (unsigned i=0;i<FIFO_SLOTS;++i) if (!fifo_slots[i].id) { free_slot=&fifo_slots[i]; break; }
    if (!free_slot || fifo_next==INT32_MAX) return FIFO_FULL;
    char name[FIFO_PATH_LIMIT];
    memcpy(name,data,(size_t)size); name[size]='\0';
    struct stat expected, actual;
    if (lstat(name,&expected)) return FIFO_OS;
    if (!S_ISFIFO(expected.st_mode)) return FIFO_NOT_FIFO;
    int fd=open(name,O_RDONLY|O_NONBLOCK|O_CLOEXEC|O_NOFOLLOW);
    if (fd<0) return FIFO_OS;
    if (fstat(fd,&actual) || !S_ISFIFO(actual.st_mode) ||
        expected.st_dev!=actual.st_dev || expected.st_ino!=actual.st_ino) {
        (void)close(fd);
        return FIFO_NOT_FIFO;
    }
    if (!fifo_cleanup_registered) {
        if (atexit(fifo_cleanup)) { (void)close(fd); return FIFO_OS; }
        fifo_cleanup_registered=1;
    }
    *free_slot=(struct fifo_slot){.fd=fd,.id=++fifo_next};
    return free_slot->id;
}
static int fifo_close_owned(int32_t handle) {
    struct fifo_slot* slot=fifo_find(handle);
    if (!slot) return 0;
    int fd=slot->fd;
    *slot=(struct fifo_slot){0};
    /* Don't retry close after EINTR: the descriptor may already be released. */
    return close(fd)==0;
}
static int64_t fifo_now_ms(void) {
    struct timespec value;
    if (clock_gettime(CLOCK_MONOTONIC,&value)) return -1;
    return (int64_t)value.tv_sec*1000 + value.tv_nsec/1000000;
}
static int fifo_wait_owned(int32_t handle, int timeout_ms) {
    const struct fifo_slot* slot=fifo_find(handle);
    if (!slot || timeout_ms<0 || timeout_ms>60000) return FIFO_BAD;
    const int64_t begin=fifo_now_ms();
    if (begin<0) return FIFO_OS;
    int delay=timeout_ms;
    struct pollfd p={.fd=slot->fd,.events=POLLIN};
    for (;;) {
        int rc=poll(&p,1,delay);
        if (rc>0) {
            if (p.revents&(POLLNVAL|POLLERR)) return FIFO_OS;
            return (p.revents&POLLIN ? FIFO_READABLE : 0) |
                   (p.revents&POLLHUP ? FIFO_HANGUP : 0);
        }
        if (!rc) return 0;
        if(errno!=EINTR) return FIFO_OS;
        const int64_t now=fifo_now_ms();
        if (now<begin) return FIFO_OS;
        if(now-begin>=timeout_ms) return 0;
        delay=timeout_ms-(int)(now-begin);
    }
}
static int fifo_read_owned(int32_t handle, unsigned char* bytes, unsigned capacity) {
    struct fifo_slot* slot=fifo_find(handle);
    if (!slot || !bytes || !capacity || capacity>FIFO_CHUNK_LIMIT) return FIFO_BAD;
    ssize_t got=read(slot->fd,bytes,capacity);
    if (got>=0) return got ? (int)got : FIFO_EOF;
    if (errno==EAGAIN || errno==EWOULDBLOCK || errno==EINTR) return FIFO_WAITING;
    return FIFO_OS;
}

int32_t __aevix_fifo_input_open(const uint8_t* path, int32_t len) { return fifo_open_owned(path,len); }
int32_t __aevix_fifo_input_wait(int32_t handle, int32_t timeout) { return fifo_wait_owned(handle,timeout); }
int32_t __aevix_fifo_input_close(int32_t handle) { return fifo_close_owned(handle); }
int32_t __aevix_fifo_input_status(int32_t handle) {
    const struct fifo_slot* slot=fifo_find(handle);
    return slot ? slot->status : FIFO_BAD;
}
void __aevix_fifo_input_read(int32_t handle,int32_t limit,uint8_t** bytes,int32_t* length) {
    *bytes=NULL; *length=0;
    struct fifo_slot* slot=fifo_find(handle);
    if(!slot) return;
    if(limit<=0 || limit>FIFO_CHUNK_LIMIT) { slot->status=FIFO_BAD; return; }
    uint8_t buffer[FIFO_CHUNK_LIMIT];
    const int amount=fifo_read_owned(handle,buffer,(unsigned)limit);
    slot->status=amount>0 ? 0 : (amount==0 ? 1 : amount);
    if(amount>0) {
        *bytes=__aevix_alloc(amount);
        *length=amount;
        memcpy(*bytes,buffer,(size_t)amount);
    }
}
#else
int32_t __aevix_fifo_input_open(const uint8_t* path, int32_t len) { (void)path; (void)len; return -6; }
int32_t __aevix_fifo_input_wait(int32_t handle, int32_t timeout) { (void)handle; (void)timeout; return -6; }
int32_t __aevix_fifo_input_close(int32_t handle) { (void)handle; return 0; }
int32_t __aevix_fifo_input_status(int32_t handle) { (void)handle; return -6; }
void __aevix_fifo_input_read(int32_t handle,int32_t limit,uint8_t** bytes,int32_t* length) {
    (void)handle; (void)limit; *bytes=NULL; *length=0;
}
#endif
