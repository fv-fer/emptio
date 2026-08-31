// Quick "od" (min) presets for numeric search filters. Price gets the
// canonical list; the attribute map covers the curated templates' numeric
// fields, keyed by attribute key (the same cross-client contract as the
// "+" boolean pool and the listing-page icons). Selecting a preset fills the
// "od" input — the from–to pair stays fully editable.

export const PRICE_PRESETS = [1000, 2000, 4000, 5000, 8000, 10000, 12500, 15000];

const NUM_PRESETS: Record<string, number[]> = {
  // vehicles
  year: [2015, 2018, 2020, 2022, 2024],
  mileage_km: [50000, 100000, 150000, 200000, 250000],
  power_hp: [75, 100, 130, 150, 200],
  power_kw: [50, 75, 100, 150],
  engine_size_cm3: [1200, 1600, 2000, 2500, 3000],
  owner_count: [1, 2, 3],
  doors_count: [3, 5],
  seats_count: [2, 5, 7],
  // real estate
  area_m2: [30, 50, 70, 90, 120],
  rooms: [1, 2, 3, 4],
  floor: [1, 2, 3, 5, 10],
  bathrooms_count: [1, 2, 3],
  year_built: [1990, 2000, 2010, 2020],
  sea_distance_m: [100, 500, 1000, 2000],
  stars: [3, 4, 5],
  bedrooms_count: [1, 2, 3, 4],
  max_guests: [2, 4, 6, 8],
  // electronics & appliances
  storage_gb: [64, 128, 256, 512, 1000],
  ram_gb: [4, 8, 16, 32],
  ssd_storage_gb: [256, 512, 1000],
  screen_size_inch: [13, 15, 17, 24, 27],
  refresh_rate_hz: [60, 120, 144],
  capacity_liters: [100, 200, 300, 400, 500],
  load_kg: [5, 7, 9],
  // business & industrial
  payload_kg: [500, 1000, 2000, 5000],
  capacity_kg: [1000, 2000, 3000],
  weight_tons: [5, 10, 20],
  working_hours: [1000, 3000, 5000, 10000],
};

/** Preset "od" values for an attribute key, or undefined when it has none. */
export const presetsFor = (key: string): number[] | undefined => NUM_PRESETS[key];
