#pragma once

#include <array>
#include <string_view>

namespace aevix {
inline constexpr std::string_view fixed_conversion_target(std::string_view name) {
    constexpr std::array<std::string_view, 10> targets{
        "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64",
    };
    if (name.substr(0, 3) != "to_") return {};
    const auto target = name.substr(3);
    for (auto v : targets) if (v == target) return v;
    return {};
}
}  // namespace aevix
