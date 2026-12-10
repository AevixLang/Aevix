/* A bounded executor with exactly one synchronous owner. No worker gets an
 * arena, owner pointer, or OS resource. The compiler must check every callback. */
#if !defined(_WIN32)
#include <pthread.h>
enum { AEVIX_EMPTY, AEVIX_QUEUED, AEVIX_RUNNING, AEVIX_DONE, AEVIX_CANCELED };
enum { AEVIX_POOL_MAX_WORKERS=8, AEVIX_POOL_MAX_SLOTS=64 };
struct aevix_async_slot {
    int32_t id, state;
    int64_t (*fn)(int64_t);
    int64_t input, result;
};
static struct {
    pthread_mutex_t lock;
    pthread_cond_t update;
    pthread_t workers[AEVIX_POOL_MAX_WORKERS];
    struct aevix_async_slot slots[AEVIX_POOL_MAX_SLOTS];
    int32_t id, next;
    int used, capacity, closing, registered;
} aevix_async;

static struct aevix_async_slot* aevix_pool_find(int32_t id) {
    if (id <= 0) return NULL;
    for (int i=0; i<aevix_async.capacity; ++i)
        if (aevix_async.slots[i].id==id && aevix_async.slots[i].state!=AEVIX_EMPTY)
            return &aevix_async.slots[i];
    return NULL;
}
static void* aevix_pool_worker(void* unused) {
    (void)unused;
    aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
    for (;;) {
        struct aevix_async_slot* s=NULL;
        for (int i=0;i<aevix_async.capacity;++i) {
            struct aevix_async_slot* c=&aevix_async.slots[i];
            if (c->state==AEVIX_QUEUED && (!s || c->id<s->id)) s=c;
        }
        if (!s && aevix_async.closing) break;
        if (!s) {
            aevix_pair_must(pthread_cond_wait(&aevix_async.update,&aevix_async.lock));
            continue;
        }
        s->state=AEVIX_RUNNING;
        int64_t (*fn)(int64_t)=s->fn;
        int64_t input=s->input;
        aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
        int64_t result=fn(input);
        aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
        s->result=result;
        s->state=AEVIX_DONE;
        aevix_pair_must(pthread_cond_broadcast(&aevix_async.update));
    }
    aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
    return NULL;
}
static void aevix_pool_shutdown(void) {
    aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
    aevix_async.closing=1;
    aevix_pair_must(pthread_cond_broadcast(&aevix_async.update));
    aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
    while (aevix_async.used)
        aevix_pair_must(pthread_join(aevix_async.workers[--aevix_async.used],NULL));
    aevix_pair_must(pthread_cond_destroy(&aevix_async.update));
    aevix_pair_must(pthread_mutex_destroy(&aevix_async.lock));
    aevix_async.id=0;
}
static void aevix_pool_cleanup(void) {
    if (aevix_async.id) aevix_pool_shutdown();
}
#endif

int32_t __aevix_task_pool_open(int32_t workers, int32_t capacity) {
#if defined(_WIN32)
    (void)workers; (void)capacity; return -3;
#else
    if (workers<1 || workers>AEVIX_POOL_MAX_WORKERS || capacity<workers ||
        capacity>AEVIX_POOL_MAX_SLOTS) return -1;
    if (aevix_async.id) return -2;
    if (aevix_async.next == INT32_MAX) return -4;
    if (!aevix_async.registered) {
        if (atexit(aevix_pool_cleanup) != 0) return -4;
        aevix_async.registered=1;
    }
    if (pthread_mutex_init(&aevix_async.lock,NULL)) return -4;
    if (pthread_cond_init(&aevix_async.update,NULL)) {
        aevix_pair_must(pthread_mutex_destroy(&aevix_async.lock));
        return -4;
    }
    aevix_async.capacity=capacity;
    aevix_async.closing=0;
    memset(aevix_async.slots,0,sizeof(aevix_async.slots));
    for (;aevix_async.used<workers;++aevix_async.used)
        if (pthread_create(&aevix_async.workers[aevix_async.used],NULL,aevix_pool_worker,NULL)) break;
    if (aevix_async.used!=workers) {
        aevix_pool_shutdown();
        return -4;
    }
    return aevix_async.id=++aevix_async.next;
#endif
}
int32_t __aevix_task_submit_i64(int32_t pool, int64_t (*fn)(int64_t), int64_t input) {
#if defined(_WIN32)
    (void)pool; (void)fn; (void)input; return -3;
#else
    if (pool<=0 || pool!=aevix_async.id || !fn) return -2;
    if (aevix_async.next==INT32_MAX) return -4;
    aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
    int32_t id=0;
    for(int i=0;i<aevix_async.capacity;++i) {
        struct aevix_async_slot* s=&aevix_async.slots[i];
        if(s->state!=AEVIX_EMPTY) continue;
        id=++aevix_async.next;
        *s=(struct aevix_async_slot){ .id=id, .state=AEVIX_QUEUED, .fn=fn, .input=input };
        aevix_pair_must(pthread_cond_broadcast(&aevix_async.update));
        break;
    }
    aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
    return id;
#endif
}
int32_t __aevix_task_cancel(int32_t pool, int32_t job) {
#if defined(_WIN32)
    (void)pool; (void)job; return -3;
#else
    if (pool<=0 || pool!=aevix_async.id) return -2;
    aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
    struct aevix_async_slot* s=aevix_pool_find(job);
    int32_t result=s ? 0 : -2;
    if (s && s->state==AEVIX_QUEUED) {
        s->state=AEVIX_CANCELED;
        result=1;
        aevix_pair_must(pthread_cond_broadcast(&aevix_async.update));
    }
    aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
    return result;
#endif
}
int32_t __aevix_task_take_i64(int32_t pool, int32_t job, int64_t* out) {
#if defined(_WIN32)
    (void)pool; (void)job; (void)out; return -3;
#else
    if (pool<=0 || pool!=aevix_async.id || !out) return -2;
    aevix_pair_must(pthread_mutex_lock(&aevix_async.lock));
    struct aevix_async_slot* s=aevix_pool_find(job);
    int32_t result=-2;
    if (s) {
        while(s->state==AEVIX_RUNNING || s->state==AEVIX_QUEUED)
            aevix_pair_must(pthread_cond_wait(&aevix_async.update,&aevix_async.lock));
        result=s->state==AEVIX_DONE ? 0 : 1;
        if (!result) *out=s->result;
        *s=(struct aevix_async_slot){0};
    }
    aevix_pair_must(pthread_mutex_unlock(&aevix_async.lock));
    return result;
#endif
}
int32_t __aevix_task_pool_close(int32_t pool) {
#if defined(_WIN32)
    (void)pool; return 0;
#else
    if (pool<=0 || pool!=aevix_async.id) return 0;
    aevix_pool_shutdown();
    return 1;
#endif
}
