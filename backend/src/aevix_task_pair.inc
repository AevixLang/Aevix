/* Each invocation owns both copied scalar inputs, both thread identifiers,
 * and all synchronization. The compiler admits only effect-free callbacks.
 * A failed partial start wakes already-created workers without admitting work.
 */
#if !defined(_WIN32)
#include <pthread.h>
struct aevix_pair_scope {
    pthread_mutex_t lock;
    pthread_cond_t ready;
    int admission;
};
struct aevix_pair_slot {
    struct aevix_pair_scope* scope;
    int64_t (*evaluate)(int64_t);
    int64_t input;
    int64_t result;
};

static void aevix_pair_must(int status) {
    // An unexpected error on private initialized pthread objects means we
    // cannot safely reclaim their stack storage; fail closed rather than UAF.
    if (status != 0) {
        fputs("Aevix task synchronization failure\n", stderr);
        abort();
    }
}

static void* aevix_pair_worker(void* opaque) {
    struct aevix_pair_slot* slot = opaque;
    aevix_pair_must(pthread_mutex_lock(&slot->scope->lock));
    while (slot->scope->admission == 0)
        aevix_pair_must(pthread_cond_wait(&slot->scope->ready, &slot->scope->lock));
    const int run = slot->scope->admission > 0;
    aevix_pair_must(pthread_mutex_unlock(&slot->scope->lock));
    if (run) slot->result = slot->evaluate(slot->input);
    return NULL;
}
#endif

int32_t __aevix_task_pair_i64(int64_t (*evaluate)(int64_t), int64_t first, int64_t second,
                               int64_t* out_first, int64_t* out_second) {
    if (!evaluate || !out_first || !out_second || out_first == out_second) return 2;
#if defined(_WIN32)
    (void)first; (void)second;
    return 3;
#else
    struct aevix_pair_scope scope = { .admission = 0 };
    if (pthread_mutex_init(&scope.lock, NULL) != 0) return 1;
    if (pthread_cond_init(&scope.ready, NULL) != 0) {
        aevix_pair_must(pthread_mutex_destroy(&scope.lock));
        return 1;
    }
    struct aevix_pair_slot slots[2] = {
        { .scope = &scope, .evaluate = evaluate, .input = first, .result = 0 },
        { .scope = &scope, .evaluate = evaluate, .input = second, .result = 0 },
    };
    pthread_t workers[2];
    unsigned started = 0;
    for (; started < 2; ++started)
        if (pthread_create(&workers[started], NULL, aevix_pair_worker, &slots[started]) != 0) break;

    aevix_pair_must(pthread_mutex_lock(&scope.lock));
    scope.admission = started == 2 ? 1 : -1;
    aevix_pair_must(pthread_cond_broadcast(&scope.ready));
    aevix_pair_must(pthread_mutex_unlock(&scope.lock));
    for (unsigned i = 0; i < started; ++i) aevix_pair_must(pthread_join(workers[i], NULL));
    aevix_pair_must(pthread_cond_destroy(&scope.ready));
    aevix_pair_must(pthread_mutex_destroy(&scope.lock));
    if (started != 2) return 1;
    *out_first = slots[0].result;
    *out_second = slots[1].result;
    return 0;
#endif
}
