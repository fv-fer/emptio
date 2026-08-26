/** NativeWind v4 preset — same tokens as web, hex fallbacks for RN above. */
const tokensPreset = require("@emptio/tokens/tailwind.preset");

module.exports = {
  presets: [tokensPreset],
  content: ["./app/**/*.{ts,tsx}", "./src/**/*.{ts,tsx}"],
};
