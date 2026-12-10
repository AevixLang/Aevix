/* Included by the synchronous Aevix runtime after the stdin registry.
 * All terminal mode changes and reads belong to the calling thread.
 * This module does not consume any descriptor except active stdin. */
#if !defined(_WIN32)
static struct termios aevix_saved_input;
static struct sigaction aevix_default_action;
static const int aevix_terminal_signals[] = { SIGINT, SIGTERM, SIGHUP };
static volatile sig_atomic_t aevix_raw_active;
static int32_t aevix_raw_handle;
static int32_t aevix_raw_next = 1;
static int aevix_raw_hook;
static int aevix_key_state, aevix_key_queued = -1;
static int64_t aevix_key_until;

static int64_t aevix_key_ms(void) {
    struct timespec value = {0};
    if (clock_gettime(CLOCK_MONOTONIC, &value) != 0 ||
        value.tv_sec < 0 || (uint64_t)value.tv_sec > ((uint64_t)INT64_MAX - 1000) / 1000)
        return -1;
    return (int64_t)value.tv_sec * 1000 + value.tv_nsec / 1000000;
}

static void aevix_raw_signal(int signo) {
    /* POSIX async-signal-safe calls only. The handler is installed with the
     * session signals masked, and only over default dispositions. */
    if (aevix_raw_active) (void)tcsetattr(STDIN_FILENO, TCSANOW, &aevix_saved_input);
    (void)sigaction(signo, &aevix_default_action, NULL);
    (void)kill(getpid(), signo);
}

static int aevix_raw_mask(sigset_t* previous) {
    sigset_t mask;
    if (sigemptyset(&mask) != 0) return 0;
    for (size_t i = 0; i < sizeof(aevix_terminal_signals)/sizeof(int); ++i)
        if (sigaddset(&mask, aevix_terminal_signals[i]) != 0) return 0;
    return sigprocmask(SIG_BLOCK, &mask, previous) == 0;
}

static int aevix_raw_restore_mode(void) {
    int result;
    do { result = tcsetattr(STDIN_FILENO, TCSANOW, &aevix_saved_input); } while (result == -1 && errno == EINTR);
    return result == 0;
}

static int aevix_raw_close_now(void) {
    if (!aevix_raw_active) return 1;
    sigset_t previous;
    if (!aevix_raw_mask(&previous)) return 0;
    if (!aevix_raw_restore_mode()) {
        (void)sigprocmask(SIG_SETMASK, &previous, NULL);
        return 0;
    }
    aevix_raw_active = 0;
    aevix_raw_handle = 0;
    aevix_key_state = 0;
    aevix_key_queued = -1;
    for (size_t i = 0; i < sizeof(aevix_terminal_signals)/sizeof(int); ++i)
        (void)sigaction(aevix_terminal_signals[i], &aevix_default_action, NULL);
    (void)sigprocmask(SIG_SETMASK, &previous, NULL);
    return 1;
}

static void aevix_raw_atexit(void) { (void)aevix_raw_close_now(); }
#endif

int32_t __aevix_terminal_keys_open(void) {
#if defined(_WIN32)
    return 0;
#else
    if (!isatty(STDIN_FILENO)) return 0;
    if (aevix_raw_active || aevix_stdin_line_used) return -1;
    if (aevix_raw_next == INT32_MAX) return -2;
    sigset_t previous;
    if (!aevix_raw_mask(&previous)) return -2;
    int32_t result = -2;
    size_t installed = 0;
    const size_t count = sizeof(aevix_terminal_signals)/sizeof(int);
    struct sigaction action = {0};
    struct sigaction candidate = {0};
    if (tcgetattr(STDIN_FILENO, &aevix_saved_input) != 0) goto rollback;
    for (size_t i = 0; i < count; ++i) {
        if (sigaction(aevix_terminal_signals[i], NULL, &candidate) != 0) goto rollback;
        if (candidate.sa_handler != SIG_DFL) { result = -1; goto rollback; }
    }
    aevix_default_action.sa_handler = SIG_DFL;
    aevix_default_action.sa_flags = 0;
    (void)sigemptyset(&aevix_default_action.sa_mask);
    if (!aevix_raw_hook) {
        if (atexit(aevix_raw_atexit) != 0) goto rollback;
        aevix_raw_hook = 1;
    }
    action.sa_handler = aevix_raw_signal;
    (void)sigemptyset(&action.sa_mask);
    for (size_t i = 0; i < count; ++i) (void)sigaddset(&action.sa_mask, aevix_terminal_signals[i]);
    for (; installed < count; ++installed)
        if (sigaction(aevix_terminal_signals[installed], &action, NULL) != 0) goto rollback;
    struct termios mode = aevix_saved_input;
    mode.c_lflag &= (tcflag_t)~(ICANON | ECHO);
    mode.c_cc[VMIN] = 1;
    mode.c_cc[VTIME] = 0;
#ifdef VSUSP
    const long disabled = fpathconf(STDIN_FILENO, _PC_VDISABLE);
    if (disabled >= 0 && disabled <= 255) mode.c_cc[VSUSP] = (cc_t)disabled;
#endif
    if (tcsetattr(STDIN_FILENO, TCSANOW, &mode) != 0) goto rollback;
    aevix_raw_active = 1;
    aevix_raw_handle = aevix_raw_next++;
    aevix_key_state = 0;
    aevix_key_queued = -1;
    result = aevix_raw_handle;
    (void)sigprocmask(SIG_SETMASK, &previous, NULL);
    return result;
rollback:
    while (installed) (void)sigaction(aevix_terminal_signals[--installed], &aevix_default_action, NULL);
    (void)sigprocmask(SIG_SETMASK, &previous, NULL);
    return result;
#endif
}

int32_t __aevix_terminal_keys_close(int32_t handle) {
#if defined(_WIN32)
    (void)handle;
    return 0;
#else
    return aevix_raw_active && handle == aevix_raw_handle && aevix_raw_close_now();
#endif
}

int32_t __aevix_terminal_keys_read(int32_t handle, int32_t timeout_ms) {
#if defined(_WIN32)
    (void)handle; (void)timeout_ms;
    return -2;
#else
    if (!aevix_raw_active || handle != aevix_raw_handle) return -2;
    if (timeout_ms < 0 || timeout_ms > 60000) return -3;
    if (aevix_key_queued >= 0) {
        int32_t result = aevix_key_queued;
        aevix_key_queued = -1;
        return result;
    }
    int64_t now = aevix_key_ms();
    if (now < 0 || now > INT64_MAX - (int64_t)timeout_ms - 35) return -3;
    const int64_t deadline = now + timeout_ms;
    for (;;) {
        now = aevix_key_ms();
        if (now < 0) return -3;
        if (aevix_key_state && now >= aevix_key_until) {
            int32_t result = aevix_key_state == 1 ? 27 : -4;
            aevix_key_state = 0;
            return result;
        }
        int64_t target = deadline;
        if (aevix_key_state && aevix_key_until < target) target = aevix_key_until;
        int wait = target > now ? (int)(target - now) : 0;
        struct pollfd fd = { .fd = STDIN_FILENO, .events = POLLIN };
        const int ready = poll(&fd, 1, wait);
        if (ready == 0) {
            if (aevix_key_state && aevix_key_ms() >= aevix_key_until) continue;
            return -1;
        }
        if (ready < 0) {
            if (errno == EINTR) return -1;
            return -3;
        }
        if (!(fd.revents & POLLIN)) return -2;
        unsigned char byte;
        ssize_t size = read(STDIN_FILENO, &byte, 1);
        if (size == 0) return -2;
        if (size < 0) return errno == EINTR || errno == EAGAIN ? -1 : -3;
        if (aevix_key_state == 0) {
            if (byte != 27) return byte;
            aevix_key_state = 1;
            aevix_key_until = now + 35;
        } else if (aevix_key_state == 1) {
            if (byte == '[' || byte == 'O') aevix_key_state = 2;
            else {
                aevix_key_queued = byte;
                aevix_key_state = 0;
                return 27;
            }
        } else if (byte >= 64 && byte <= 126) {
            aevix_key_state = 0;
            if (byte == 'A') return 256;
            if (byte == 'B') return 257;
            if (byte == 'C') return 258;
            if (byte == 'D') return 259;
            return -4;
        } else if (++aevix_key_state >= 16) {
            aevix_key_state = 0;
            return -4;
        }
        if (now >= deadline) return -1; // keep a partial sequence for next call
    }
#endif
}
