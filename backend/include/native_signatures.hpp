#pragma once

#include <map>
#include <stdexcept>
#include <string>
#include <string_view>
#include <vector>

namespace aevix {

struct NativeSignature {
    std::vector<std::string> params;
    std::string result; // empty for void
};
using NativeSignatures = std::map<std::string, NativeSignature>;

struct NativeDriverArgs {
    std::string source;
    std::string signatures;
    bool json_diagnostics = false;
};

/** Read the explicit optional driver-only signature sidecar argument. */
NativeDriverArgs parse_native_driver_args(int argc, char** argv,
                                          bool allow_json_diagnostics = false);
NativeSignatures read_native_signatures(const std::string& path);
bool reserved_native_symbol(std::string_view name);

inline std::string_view canonical_native_scalar(std::string_view name) {
    if (name == "int") return "i32";
    if (name == "float") return "f64";
    return name;
}

} // namespace aevix
