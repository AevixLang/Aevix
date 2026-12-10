#pragma once

#include <string>
#include <string_view>

namespace aevix_builtin_sum {

inline bool is_kind(std::string_view nominal, std::string_view kind) {
    return nominal.size() > kind.size() + 2 && nominal.front() == '$' &&
           nominal.substr(1, kind.size()) == kind && nominal[kind.size() + 1] == '$';
}

inline bool pattern_owner(std::string_view nominal, std::string_view owner) {
    return nominal == owner ||
           ((owner == "Option" || owner == "Result") && is_kind(nominal, owner));
}

inline std::string describe(const std::string& nominal) {
    const std::string kind = is_kind(nominal, "Result") ? "Result" :
                             is_kind(nominal, "Option") ? "Option" : "";
    if (kind.empty()) return nominal;
    auto hex = [](char c) -> int {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        return -1;
    };
    std::string out = kind + "<";
    for (std::size_t n = kind.size() + 2; n < nominal.size();) {
        if (nominal[n] == '$') { out += ','; ++n; continue; }
        if (n + 1 >= nominal.size()) return nominal;
        const int hi = hex(nominal[n++]), lo = hex(nominal[n++]);
        if (hi < 0 || lo < 0) return nominal;
        out += static_cast<char>(hi * 16 + lo);
    }
    return out + ">";
}

} // namespace aevix_builtin_sum
