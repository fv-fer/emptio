/** Shared preset for web (Tailwind v4 @config) and NativeWind v4. */
module.exports = {
  theme: {
    extend: {
      colors: {
        bg: "var(--bg)",
        surface: "var(--surface)",
        fg: "var(--fg)",
        muted: "var(--muted)",
        border: "var(--border)",
        accent: { DEFAULT: "var(--accent)", strong: "var(--accent-strong)", soft: "var(--accent-soft)" },
        sun: { DEFAULT: "var(--sun)", deep: "var(--sun-deep)", soft: "var(--sun-soft)" },
        success: "var(--success)",
        danger: "var(--danger)",
        "fg-soft": "var(--fg-soft)",
      },
      fontFamily: {
        // Expo loads the family under its static-weight name (@expo-google-fonts).
        display: ["BricolageGrotesque_800ExtraBold", "system-ui", "sans-serif"],
        body: ["system-ui", "sans-serif"],
        mono: ["ui-monospace", "monospace"],
      },
      borderRadius: { DEFAULT: "12px", lg: "18px" },
    },
  },
};
