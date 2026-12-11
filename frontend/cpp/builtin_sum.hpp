#pragma once

#include <optional>
#include <string>
#include <vector>

namespace aevix {

struct BuiltinSum {
    std::string kind;
    std::vector<std::string> arguments;

    std::string spelling() const {
        std::string text = kind + "<";
        for (const auto& arg : arguments) {
            if (text.back() != '<') text += ",";
            text += arg;
        }
        return text + ">";
    }

    // These names cannot be written as Aevix identifiers. Encoding each byte
    // also keeps array markers and module separators out of backend type names.
    std::string internal_name() const {
        const char* hex = "0123456789abcdef";
        std::string key = "$" + kind;
        for (const auto& arg : arguments) {
            key += "$";
            for (const unsigned char byte : arg) {
                key += hex[byte >> 4];
                key += hex[byte & 15];
            }
        }
        return key;
    }
};

inline bool is_builtin_sum(const std::string& kind) {
    return kind == "Result" || kind == "Option";
}

// The parser restricts arguments to non-generic types. This helper decodes
// its canonical spelling after import aliases have rewritten ordinary types.
inline std::optional<BuiltinSum> read_applied_type(const std::string& text) {
    const auto left = text.find('<');
    if (left == std::string::npos || text.back() != '>') return {};
    BuiltinSum result;
    result.kind = text.substr(0, left);
    if (result.kind.empty()) return {};
    std::size_t next = left + 1;
    const auto end = text.size() - 1;
    while (next < end) {
        const auto comma = text.find(',', next);
        const auto stop = comma == std::string::npos ? end : comma;
        const auto arg = text.substr(next, stop - next);
        if (arg.empty() || arg.find_first_of("<>") != std::string::npos) return {};
        result.arguments.push_back(arg);
        next = stop + 1;
    }
    if (result.arguments.empty() || result.arguments.size() > 4) return {};
    return result;
}

inline std::optional<BuiltinSum> read_builtin_sum(const std::string& text) {
    auto result = read_applied_type(text);
    if (!result || !is_builtin_sum(result->kind)) return {};
    const std::size_t arity = result->kind == "Option" ? 1 : 2;
    if (result->arguments.size() != arity) return {};
    return result;
}

} // namespace aevix
