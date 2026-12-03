"""Exercise address-space reclamation across nested epoch checkpoints."""

from pathlib import Path
import subprocess


ROOT = Path(__file__).resolve().parents[2]


def test_epoch_releases_new_chunks_and_keeps_earlier_ones(tmp_path):
    fixture = tmp_path / "arena.c"
    fixture.write_text(
        r"""
#include <stdint.h>
#include <stdlib.h>

#if defined(_WIN32)
#include <windows.h>

static int mapped(uintptr_t address) {
    MEMORY_BASIC_INFORMATION info;
    return VirtualQuery((void *)address, &info, sizeof(info)) &&
           info.State == MEM_COMMIT;
}
#elif defined(__APPLE__)
#include <mach/mach.h>
#include <mach/mach_vm.h>

static int mapped(uintptr_t address) {
    mach_vm_address_t start = address;
    mach_vm_size_t size;
    vm_region_basic_info_data_64_t info;
    mach_msg_type_number_t count = VM_REGION_BASIC_INFO_COUNT_64;
    mach_port_t object;
    const kern_return_t result = mach_vm_region(
        mach_task_self(), &start, &size, VM_REGION_BASIC_INFO_64,
        (vm_region_info_t)&info, &count, &object
    );
    if (result != KERN_SUCCESS) return 0;
    if (MACH_PORT_VALID(object)) mach_port_deallocate(mach_task_self(), object);
    return start <= address && address - start < size;
}
#else
#include <sys/mman.h>
#include <unistd.h>

static int mapped(uintptr_t address) {
    const size_t page_size = (size_t)sysconf(_SC_PAGESIZE);
    unsigned char state;
    address -= address % page_size;
    return mincore((void *)address, page_size, (void *)&state) == 0;
}
#endif

extern void *__aevix_alloc(int32_t bytes);
extern int32_t __aevix_epoch_begin(void);
extern void __aevix_epoch_end(int32_t saved);

int main(void) {
    unsigned char *permanent = __aevix_alloc(64);
    permanent[0] = 11;
    if ((uintptr_t)permanent % 64) return 1;
    int32_t outer = __aevix_epoch_begin();
    unsigned char *outer_data = __aevix_alloc(65 * 1024 * 1024);
    uintptr_t outer_address = (uintptr_t)outer_data;
    outer_data[0] = 22;
    int32_t inner = __aevix_epoch_begin();
    uintptr_t inner_address = (uintptr_t)__aevix_alloc(65 * 1024 * 1024);
    if (!mapped(outer_address) || !mapped(inner_address)) return 2;

    __aevix_epoch_end(inner);
    if (mapped(inner_address) || outer_data[0] != 22) return 3;

    __aevix_epoch_end(outer);
    if (mapped(outer_address) || permanent[0] != 11) return 4;
    return 0;
}
""",
        encoding="utf-8",
    )
    runtime = ROOT / "backend" / "build" / "runtime.o"
    program = tmp_path / "arena.exe"
    subprocess.run(["clang", fixture, runtime, "-lm", "-o", program], check=True)
    subprocess.run([program], check=True)
