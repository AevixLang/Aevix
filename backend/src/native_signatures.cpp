#include "native_signatures.hpp"

#include <array>
#include <fstream>
#include <set>
#include <nlohmann/json.hpp>

namespace aevix {

static constexpr std::string_view flag = "--native-signatures";
static constexpr size_t max_signature_bytes = 64 * 1024;
static constexpr size_t max_symbols = 64;
static constexpr size_t max_params = 16;

NativeDriverArgs parse_native_driver_args(int argc, char** argv, bool allow_json_diagnostics) {
    NativeDriverArgs args;
    int offset = 2;
    if (offset < argc && std::string_view(argv[offset]).substr(0, 1) != "-") {
        args.source = argv[offset++];
    }
    while (offset < argc) {
        const std::string_view option = argv[offset++];
        if (option == flag && args.signatures.empty() && offset < argc && argv[offset][0]) {
            args.signatures = argv[offset++];
        } else if (option == "--json-diagnostics" && allow_json_diagnostics && !args.json_diagnostics) {
            args.json_diagnostics = true;
        } else {
            throw std::runtime_error("invalid or duplicate compiler option '" + std::string(option) + "'");
        }
    }
    return args;
}

static bool valid_native_symbol(std::string_view name) {
    const auto alpha = [](char c) {
        return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '_';
    };
    if (name.empty() || name.size() > 128 || !alpha(name.front())) return false;
    for (char c : name) {
        if (!alpha(c) && !(c >= '0' && c <= '9')) return false;
    }
    return true;
}

bool reserved_native_symbol(std::string_view name) {
    // Includes codegen/runtime linker names, not only Aevix callable builtins.
    static const std::set<std::string_view> reserved = {
        "_start", "main", "printf", "strlen", "memcpy", "memmove", "memset", "memcmp",
        "aevix_assert", "aevix_rand",
        "time_monotonic_ns", "time_sleep_ns",
        "task_pair_i64", "task_pool_open", "task_submit_i64", "task_cancel", "task_take_i64", "task_pool_close", "len", "argc", "arg", "read", "write", "input", "file_open", "file_create",
        "file_next", "file_status", "file_close", "file_put", "file_stdin", "stdout_put",
        "terminal_stdout_is_tty", "terminal_stdout_size",
        "terminal_keys_open", "terminal_keys_close", "terminal_keys_read",
        "fifo_input_open", "fifo_input_wait", "fifo_input_status", "fifo_input_close", "fifo_input_read",
        "file_replace", "file_atomic_open", "file_atomic_commit", "file_contents",
        "stderr_line", "to_str", "to_int", "to_float", "to_i8", "to_i16", "to_i32",
        "to_i64", "to_u8", "to_u16", "to_u32", "to_u64", "to_f32", "to_f64",
        "substr", "split", "min", "max", "abs", "rand", "trim", "contains", "replace",
        "upper", "lower", "startswith", "endswith", "char_at", "byte_at",
        "string_from_bytes", "str_hash", "join", "assert", "exit", "sqrt", "sin",
        "cos", "tan", "log", "exp", "floor", "ceil", "pow",
    };
    return name.substr(0, 2) == "__" || name.substr(0, 5) == "llvm_" ||
           reserved.count(name) != 0;
}

static bool supported_scalar(std::string_view name) {
    return name == "i32" || name == "u32" || name == "i64" || name == "u64" ||
           name == "f32" || name == "f64";
}

NativeSignatures read_native_signatures(const std::string& path) {
    if (path.empty()) return {};
    std::ifstream file(path, std::ios::binary);
    if (!file) throw std::runtime_error("cannot open native signatures: " + path);
    std::string data(max_signature_bytes + 1, '\0');
    file.read(data.data(), data.size());
    if (file.bad()) throw std::runtime_error("cannot read native signatures: " + path);
    if (static_cast<size_t>(file.gcount()) > max_signature_bytes) {
        throw std::runtime_error("native signatures exceed 64 KiB");
    }
    data.resize(static_cast<size_t>(file.gcount()));

    using Json = nlohmann::json;
    std::array<std::set<std::string>, 4> keys;
    auto checked_schema = [&](int depth, Json::parse_event_t event, Json& value) {
        if (depth < 0 || depth >= static_cast<int>(keys.size()))
            throw std::runtime_error("native signatures are nested too deeply");
        if (event == Json::parse_event_t::object_start && depth + 1 < static_cast<int>(keys.size())) {
            keys[depth + 1].clear();
        } else if (event == Json::parse_event_t::key &&
                   !keys[depth].insert(value.get<std::string>()).second) {
            throw std::runtime_error("duplicate key in native signatures: " +
                                     value.get<std::string>());
        }
        return true;
    };
    const auto parsed = Json::parse(data, checked_schema, false);
    if (!parsed.is_object() || parsed.size() > max_symbols) {
        throw std::runtime_error("native signatures must be a JSON object with at most 64 symbols");
    }

    NativeSignatures result;
    for (auto it = parsed.begin(); it != parsed.end(); ++it) {
        const auto& sym = it.key();
        const auto& decl = it.value();
        if (!valid_native_symbol(sym) || reserved_native_symbol(sym)) {
            throw std::runtime_error("invalid or reserved native symbol '" + sym + "'");
        }
        if (!decl.is_object() || decl.size() != 2 || !decl.contains("params") ||
            !decl.contains("result") || !decl["params"].is_array() ||
            decl["params"].size() > max_params || !decl["result"].is_string()) {
            throw std::runtime_error("invalid native signature for '" + sym +
                                     "' (expected params and result; at most 16 parameters)");
        }
        NativeSignature sig;
        for (const auto& param : decl["params"]) {
            if (!param.is_string() || !supported_scalar(param.get<std::string>())) {
                throw std::runtime_error("unsupported native parameter type for '" + sym + "'");
            }
            sig.params.push_back(param.get<std::string>());
        }
        sig.result = decl["result"].get<std::string>();
        if (sig.result == "void") sig.result.clear();
        else if (!supported_scalar(sig.result)) {
            throw std::runtime_error("unsupported native result type for '" + sym + "'");
        }
        result.emplace(sym, std::move(sig));
    }
    return result;
}

} // namespace aevix
