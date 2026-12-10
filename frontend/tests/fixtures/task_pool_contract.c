#include <assert.h>
#include <errno.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static int fail_after=-1, starts;
static int intercepted_start(pthread_t* t,const pthread_attr_t* a,void*(*f)(void*),void* x) {
    if (starts++==fail_after) return EAGAIN;
    return pthread_create(t,a,f,x);
}
#define pthread_create intercepted_start
#include "aevix_task_pair.inc"
#include "aevix_scalar_pool.inc"
#undef pthread_create

static pthread_mutex_t gate = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t update = PTHREAD_COND_INITIALIZER;
static unsigned arrived, unblock, ignored_runs;

static int64_t coarse(int64_t x) {
    assert(!pthread_mutex_lock(&gate));
    ++arrived;
    assert(!pthread_cond_broadcast(&update));
    while (!unblock) assert(!pthread_cond_wait(&update,&gate));
    assert(!pthread_mutex_unlock(&gate));
    return x*3+1;
}
static int64_t canceled_callback(int64_t x) { (void)x; ++ignored_runs; return -1; }
static int64_t extra(int64_t x) { return x+70; }

int main(void) {
    assert(__aevix_task_pool_open(0,4)==-1 && __aevix_task_pool_open(4,3)==-1);
    int32_t old_pool=0, old_job=0;
    for (int repeat=0;repeat<64;++repeat) {
        for(fail_after=0;fail_after<=1;++fail_after) {
            starts=0;
            assert(__aevix_task_pool_open(2,4)==-4);
            assert(__aevix_task_submit_i64(old_pool,extra,1)==-2);
        }
        fail_after=-1;
        int32_t p=__aevix_task_pool_open(2,4);
        assert(p>old_pool && __aevix_task_pool_open(1,1)==-2);
        assert(__aevix_task_pool_close(old_pool)==0 && __aevix_task_cancel(p,old_job)==-2);
        arrived=unblock=ignored_runs=0;
        int32_t a=__aevix_task_submit_i64(p,coarse,8), b=__aevix_task_submit_i64(p,coarse,19);
        assert(a && b && a!=b);
        assert(!pthread_mutex_lock(&gate));
        while(arrived<2)assert(!pthread_cond_wait(&update,&gate));
        int32_t c=__aevix_task_submit_i64(p,canceled_callback,1), d=__aevix_task_submit_i64(p,extra,11);
        assert(c && d && !__aevix_task_submit_i64(p,extra,13));
        assert(__aevix_task_cancel(p,a)==0 && __aevix_task_cancel(p,c)==1);
        int64_t result=-1;
        assert(__aevix_task_take_i64(p,c,&result)==1 && result==-1);
        assert(__aevix_task_take_i64(p,c,&result)==-2);
        int32_t e=__aevix_task_submit_i64(p,extra,13);
        assert(e && e!=c);
        unblock=1;
        assert(!pthread_cond_broadcast(&update));
        assert(!pthread_mutex_unlock(&gate));
        assert(__aevix_task_take_i64(p,b,&result)==0 && result==58);
        assert(__aevix_task_take_i64(p,a,&result)==0 && result==25);
        assert(__aevix_task_take_i64(p,d,&result)==0 && result==81);
        assert(__aevix_task_take_i64(p,e,&result)==0 && result==83);
        assert(__aevix_task_take_i64(p,a,&result)==-2);
        assert(__aevix_task_submit_i64(p,extra,14)>0);
        assert(__aevix_task_pool_close(p)==1 && __aevix_task_pool_close(p)==0);
        assert(ignored_runs==0);
        old_pool=p; old_job=e;
    }
    puts("64 scopes / 128 startup faults: both workers live, ordered take, full pool, pending cancel, stale IDs, and shutdown");
    return 0;
}
