// Category glyph marks for every taxonomy category (roots + subcategories),
// shared by the home page, home/search drill pickers and the sell wizard.
// Pure SVG strokes, no assets.
import type { ReactNode } from "react";

const CATEGORY_GLYPHS: Record<string, ReactNode> = {
  motors: <><path d="M4 15l1.6-4.5A2 2 0 0 1 7.5 9h9a2 2 0 0 1 1.9 1.5L20 15" /><rect x="3.5" y="15" width="17" height="4" rx="1.5" /><circle cx="7.5" cy="19" r="1.6" /><circle cx="16.5" cy="19" r="1.6" /></>,
  realestate: <><rect x="4" y="10" width="16" height="6" rx="2" /><path d="M6 10V8a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v2M5 16v2M19 16v2" /></>,
  electronics: <><rect x="8" y="3.5" width="8" height="17" rx="2" /><path d="M11 17.5h2" /></>,
  "house-garden-tools": <><path d="m3 11 9-7 9 7" /><path d="M5 9.5V20h14V9.5" /><path d="M10 20v-5h4v5" /></>,
  "fashion-beauty": <><path d="m8.5 4-4 2.5L6 10l2-1v10h8V9l2 1 1.5-3.5L15.5 4a3.5 3.5 0 0 1-7 0z" /></>,
  "kids-baby": <><circle cx="7.5" cy="17.5" r="2" /><circle cx="15.5" cy="17.5" r="2" /><path d="M5.5 13h8.5a3.5 3.5 0 0 0 3.5-3.5V9h1.5" /></>,
  "sports-hobby": <><circle cx="12" cy="12" r="8" /><path d="M12 4v16M4.8 8.5c4.5 2.6 9.9 2.6 14.4 0M4.8 15.5c4.5-2.6 9.9-2.6 14.4 0" /></>,
  "tickets-events": <><path d="M4 8a2 2 0 0 1 2-2h12a2 2 0 0 1 2 2v2a2 2 0 0 0 0 4v2a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-2a2 2 0 0 0 0-4z" /><path d="M14 6v12" /></>,
  "jobs-services": <><rect x="3.5" y="7.5" width="17" height="12" rx="2" /><path d="M9 7.5V6a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v1.5" /><path d="M3.5 12.5h17" /></>,
  "business-industrial": <><circle cx="12" cy="12" r="3.2" /><path d="M12 3.5v3M12 17.5v3M3.5 12h3M17.5 12h3M6 6l2.1 2.1M15.9 15.9 18 18M18 6l-2.1 2.1M8.1 15.9 6 18" /></>,
  pets: <><circle cx="12" cy="14.5" r="3.2" /><circle cx="7.2" cy="10.5" r="1.7" /><circle cx="12" cy="8" r="1.7" /><circle cx="16.8" cy="10.5" r="1.7" /></>,
  donations: <><path d="M12 20s-7.5-4.7-9.3-9A4.6 4.6 0 0 1 12 6.8 4.6 4.6 0 0 1 21.3 11c-1.8 4.3-9.3 9-9.3 9z" /></>,
  // ── Auto Moto ────────────────────────────────────────────────────
  "motor-vehicles": <><path d="M3.5 15.5V10l1.9-4H14l2.1 4h3.2a1.7 1.7 0 0 1 1.7 1.7V15.5" /><circle cx="7.8" cy="16.4" r="1.7" /><circle cx="16.4" cy="16.4" r="1.7" /><rect x="6.8" y="7.4" width="4.6" height="2.8" rx="0.9" /></>,
  "auto-parts": <><path d="M14.7 6.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l3.77-3.77a6 6 0 0 1-7.94 7.94l-6.91 6.91a2.12 2.12 0 0 1-3-3l6.91-6.91a6 6 0 0 1 7.94-7.94l-3.76 3.76z" /></>,
  cars: <><path d="M19 16h1.8a1.2 1.2 0 0 0 1.2-1.2V11a3.4 3.4 0 0 0-1.9-3l-2-1.6a4.6 4.6 0 0 0-2.9-1H6.5c-1 0-2 .5-2.5 1.3L3 8.8A4.8 4.8 0 0 0 2 12v2.8c0 .7.5 1.2 1.2 1.2H5" /><circle cx="7.5" cy="16.5" r="1.8" /><path d="M9.3 16.5h5.4" /><circle cx="16.5" cy="16.5" r="1.8" /><path d="M5 13h14" /></>,
  motorcycles: <><circle cx="6.5" cy="17" r="2" /><circle cx="18" cy="16.5" r="2" /><path d="M8.5 17H13c2.4 0 3.2-1.6 2.2-3.5L13.5 9l-3 4.5M10.5 13.5 13 9l2 3M6.5 17 10.5 13.5" /><path d="M13 7.5c0-.8.5-1.3 1.3-1.3.8 0 1.4.6 1.4 1.3" /><path d="M6.5 15v-2.5" /></>,
  "commercial-vehicles": <><path d="M3.5 14.5V8h17v6.5" /><rect x="6" y="4.5" width="5" height="3.5" rx="0.8" /><path d="M3.5 14.5v2h3.5M20.5 14.5v2h-3.5" /><circle cx="7.5" cy="17" r="1.8" /><circle cx="16.5" cy="17" r="1.8" /><path d="M9.5 9.5h8" /></>,
  "vans-transporters": <><path d="M3 16V9.5h14l4 3v3.5" /><path d="M3 16h2.5M21 16h-2.5" /><circle cx="7.5" cy="17.4" r="1.7" /><circle cx="16.5" cy="17.4" r="1.7" /><path d="M4 12.5h8" /><path d="M6.5 9.5v3M10 9.5v3" /></>,
  trucks: <><path d="M2.5 15.5v-7h11v7" /><path d="M13.5 12h6.5a2 2 0 0 1 2 2v1.5" /><circle cx="7.5" cy="17.2" r="1.7" /><circle cx="17" cy="17.2" r="1.7" /><path d="M2.5 15.5h3M20.8 15.5H22" /><path d="M6 6.5h6" /></>,
  buses: <><rect x="3" y="5" width="18" height="12.5" rx="2.5" /><path d="M3 10.5h18M5 8.5h5M8.5 13.5h.01M11 13.5h.01M13.5 13.5h.01" /><path d="M9 17.5v2.5M15 17.5v2.5" /><circle cx="9" cy="20" r="1.4" /><circle cx="15" cy="20" r="1.4" /></>,
  trailers: <><path d="M3 16.5V9h3" /><path d="M6 12h10" /><path d="M16 10.5l3.5 2v3.5" /><rect x="3" y="12" width="9" height="5.5" rx="1" /><circle cx="7.5" cy="19.2" r="1.5" /><circle cx="17.5" cy="18.5" r="1.5" /></>,
  boats: <><path d="M4 14.5h16l-2 4.5H6Z" /><path d="M3 14.5h18" /><path d="M12 6v8.5M9.5 6c1.6-1.5 3.4-1.5 5 0" /><path d="M12 14.5V19" /></>,
  campers: <><path d="M3.5 15.5v-5.5H15l3.5 3v2.5" /><path d="M3.5 15.5h2M18.5 15.5h2" /><circle cx="7.5" cy="17.2" r="1.7" /><circle cx="15.5" cy="17.2" r="1.7" /><rect x="6" y="8" width="5.5" height="2.5" rx="0.7" /><path d="M9 5.5h6M9 8v-2.5h6V8" /></>,
  "tires-rims": <><circle cx="12" cy="12" r="8.5" /><circle cx="12" cy="12" r="3.2" /><path d="M12 3.5v2.2M12 18.3v2.2M3.5 12h2.2M18.3 12h2.2" /></>,
  "car-parts": <><rect x="10.5" y="2.5" width="3" height="4.5" rx="1" /><path d="M12 7v9.5" /><circle cx="12" cy="19" r="2.6" /></>,
  "moto-parts": <><path d="M5 13.5a7 7 0 0 1 14 0V17a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1Z" /><path d="M6.8 15.7h2.4" /><path d="M12 17.2v2.6" /></>,
  "car-audio-navigation": <><rect x="4.5" y="7.5" width="15" height="9" rx="1.8" /><circle cx="9" cy="12" r="2" /><path d="M14 10.5a2.4 2.4 0 0 1 0 3M16.4 9.3a4.9 4.9 0 0 1 0 5.4" /></>,
  "tuning-styling": <><path d="M4.2 13a7.8 7.8 0 1 1 15.6 0" /><path d="M12 13v-4.6" /><path d="m12 13 4.4 1.6" /><circle cx="12" cy="13" r="1.5" /></>,
  "car-care": <><path d="M12 3.5s6 6.3 6 10.4a6 6 0 0 1-12 0C6 9.8 12 3.5 12 3.5Z" /><path d="M8.4 13.8a3.6 3.6 0 0 0 3.6 3.6" /><circle cx="16.5" cy="5.5" r="1.1" /><circle cx="19.3" cy="8.6" r="0.9" /></>,
  // ── Nekretnine ───────────────────────────────────────────────────
  apartments: <><path d="M5 21V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v16" /><path d="M9 21v-4h6v4" /><path d="M3 21h18" /><circle cx="10" cy="8" r="0.8" /><circle cx="14" cy="8" r="0.8" /><circle cx="10" cy="12" r="0.8" /><circle cx="14" cy="12" r="0.8" /><circle cx="10" cy="16" r="0.8" /><circle cx="14" cy="16" r="0.8" /></>,
  houses: <><path d="m3 11 9-7 9 7" /><path d="M5 9.5V20h14V9.5" /><path d="M10 20v-4h4v4" /><circle cx="12" cy="8.4" r="1.4" /></>,
  "holiday-homes": <><path d="m3 11 8.5-6.5L20 11" /><path d="M5.5 10V19.5H19V10" /><path d="M10.5 19.5v-4h3.5v4" /><circle cx="18.8" cy="5.6" r="1.7" /><path d="M18.8 2.4v1M18.8 7.8v1M15.6 5.6h1M22 5.6h1" /></>,
  "commercial-realestate": <><rect x="3.5" y="6" width="17" height="14.5" rx="1.5" /><path d="M3.5 10.5h17" /><rect x="5.8" y="13" width="8.4" height="7.5" /><rect x="16" y="12" width="3" height="8.5" rx="0.6" /></>,
  land: <><path d="M3 3.5h18v17H3Z" /><path d="m4 16 5.5-6.5 4.5 4.5L20 6.5" /><path d="m7.5 4.5 2.5 4H5Z" /><path d="M7.5 4.5V3.8" /></>,
  "garages-parking": <><rect x="3.5" y="4" width="17" height="16" rx="2" /><path d="M10 8v8.5" /><path d="M10 8h3.2a2.6 2.6 0 0 1 0 5.2H10" /></>,
  // ── Elektronika ──────────────────────────────────────────────────
  phones: <><rect x="3.5" y="6" width="17" height="12" rx="1.8" /><path d="M10.8 15.6h2.4" /><circle cx="12" cy="8.4" r="0.7" /></>,
  "phone-accessories": <><rect x="4.5" y="6.5" width="7.5" height="11.5" rx="1.5" /><path d="M12 12h5.5" /><circle cx="18.6" cy="12" r="1.3" /><path d="M7 15.6h2.5" /></>,
  computers: <><rect x="6" y="3" width="12" height="15" rx="1.5" /><path d="M6 6.5h12" /><rect x="9" y="9.5" width="6" height="4.5" rx="0.6" /><circle cx="15" cy="15" r="0.8" /></>,
  laptops: <><path d="M4.5 5.5A1.5 1.5 0 0 1 6 4h12a1.5 1.5 0 0 1 1.5 1.5v7.5h-15Z" /><path d="M2.5 16.5h19a2 2 0 0 1-2 2h-15a2 2 0 0 1-2-2Z" /></>,
  "desktop-pcs": <><rect x="4" y="3.5" width="16" height="11.5" rx="1.5" /><path d="M9.5 19h5M12 15v4" /></>,
  "computer-components": <><rect x="6" y="6" width="12" height="12" rx="2" /><rect x="10" y="10" width="4" height="4" /><path d="M9 2v4M15 2v4M9 18v4M15 18v4M2 9h4M2 15h4M18 9h4M18 15h4" /></>,
  peripherals: <><rect x="5.5" y="8" width="13" height="8" rx="1.8" /><circle cx="9" cy="12" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="15" cy="12" r="1" /><path d="M18.5 12h3" /></>,
  monitors: <><rect x="3.5" y="4" width="17" height="11" rx="1.2" /><path d="M8 19h8M12 15v4" /></>,
  mice: <><rect x="8.5" y="3" width="7" height="13" rx="3.5" /><path d="M12 6.5V9" /><path d="M12 16v4.2" /><path d="M8.5 18.4H6.8" /></>,
  keyboards: <><rect x="3" y="8.5" width="18" height="7.5" rx="1.5" /><circle cx="6.5" cy="11.6" r="0.8" /><circle cx="10" cy="11.6" r="0.8" /><circle cx="13.5" cy="11.6" r="0.8" /><circle cx="17" cy="11.6" r="0.8" /><path d="M6.5 14.4h11" /></>,
  "external-storage": <><rect x="3.5" y="5.5" width="17" height="13" rx="2" /><circle cx="7.5" cy="12" r="1.1" /><circle cx="17" cy="12" r="1.1" /><path d="M10 9.5h4.5" /></>,
  "printers-scanners": <><rect x="4" y="8" width="16" height="6" rx="1" /><path d="M7 8V5h10v3" /><path d="M6 14v5h12v-5" /><path d="M9 16.5h6" /></>,
  networking: <><rect x="3" y="9.5" width="18" height="7" rx="2" /><path d="M6 4.5v4M10 3v5.5M14 3v5.5M18 4.5v4" /><circle cx="7" cy="13" r="0.7" /><circle cx="10" cy="13" r="0.7" /><circle cx="13" cy="13" r="0.7" /><path d="M17 12.3h.01M17 14.7h.01" /></>,
  gaming: <><path d="M6 11.5h4M8 9.5v4" /><path d="M15 12.5h.01M18 10.5h.01" /><rect x="2" y="6.5" width="20" height="11" rx="5.5" /></>,
  consoles: <><rect x="4" y="5.5" width="16" height="13" rx="3" /><path d="M12 5.5v13" /><path d="M8 10.5v4M10.5 12.5h.01M13.5 12.5h.01M16 10.5v4" /></>,
  "video-games": <><circle cx="12" cy="12" r="8.5" /><circle cx="12" cy="12" r="3" /><path d="M12 3.5v3M15.5 4.8l-1.5 2.6" /></>,
  "tv-audio": <><rect x="4.5" y="7" width="15" height="10.5" rx="1" /><path d="M9.5 20h5" /><path d="M6.6 7V3.8l-2 3M17.4 7V3.8l2 3" /></>,
  televisions: <><rect x="3.5" y="5" width="17" height="11" rx="1" /><path d="M8 20h8M12 16v4" /></>,
  "audio-equipment": <><rect x="6.5" y="3" width="11" height="18" rx="2" /><circle cx="12" cy="9.5" r="3.2" /><circle cx="12" cy="16.4" r="0.9" /></>,
  photography: <><path d="M3 8.5a2 2 0 0 1 2-2h2.2l1.3-2.2h7L17 6.5h2a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z" /><circle cx="12" cy="12.8" r="3.6" /></>,
  drones: <><rect x="9.5" y="10.5" width="5" height="3" rx="0.9" /><circle cx="6.5" cy="7.5" r="2" /><circle cx="17.5" cy="7.5" r="2" /><circle cx="6.5" cy="16.5" r="2" /><circle cx="17.5" cy="16.5" r="2" /><path d="M10 12h4M11.4 9.6 10.2 8.4M12.6 9.6l1.2-1.2M11.4 14.4l-1.2 1.2M12.6 14.4l1.2 1.2" /></>,
  wearables: <><rect x="9" y="3.5" width="6" height="17" rx="3" /><circle cx="12" cy="12" r="4.6" /><path d="M12 10.2V12l1.5.9" /></>,
  // ── Dom, vrt i alati · namještaj ─────────────────────────────────
  furniture: <><path d="M4.5 11V8.5a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2V11" /><path d="M3 12.8a2 2 0 0 1 4 0V14h10v-1.2a2 2 0 0 1 4 0v4a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1Z" /></>,
  sofas: <><path d="M4.5 11V8.5a2 2 0 0 1 2-2h11a2 2 0 0 1 2 2V11" /><path d="M3 12.8a2 2 0 0 1 4 0V14h10v-1.2a2 2 0 0 1 4 0v4a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1Z" /></>,
  tables: <><rect x="3.5" y="5.5" width="17" height="3" rx="1" /><path d="M7 8.5V19M17 8.5V19" /><path d="M9 19h6" /></>,
  chairs: <><rect x="6.5" y="2.5" width="11" height="5.5" rx="1.2" /><rect x="5" y="8.5" width="14" height="3.5" rx="1.2" /><path d="M7.5 12v8.5M16.5 12v8.5" /></>,
  beds: <><path d="M3 5v15.5M3 18h18M3 13.5h18M8 9.2h4.5" /></>,
  mattresses: <><rect x="3" y="8" width="18" height="9" rx="3" /><path d="M5.5 12.2c1.2-.9 2.4-.9 3.6 0s2.4.9 3.6 0 2.4-.9 3.6 0" /></>,
  wardrobes: <><rect x="4" y="3.5" width="16" height="17" rx="1.5" /><path d="M12 3.5v17" /><circle cx="8" cy="12" r="0.9" /><circle cx="16" cy="12" r="0.9" /></>,
  "office-furniture": <><rect x="3.5" y="5.5" width="17" height="2.5" rx="0.8" /><rect x="5.5" y="8" width="6.5" height="11" rx="0.8" /><path d="M5.5 11h6.5M5.5 14h6.5M16.5 8.5V19" /></>,
  "kitchen-furniture": <><rect x="3.5" y="4" width="17" height="16.5" rx="1.2" /><path d="M12 4v16.5" /><circle cx="8.2" cy="9" r="0.8" /><circle cx="15.8" cy="9" r="0.8" /><path d="M7.5 16.5h9" /></>,
  "children-furniture": <><rect x="4" y="7" width="16" height="8.5" rx="1.5" /><path d="M5.5 7V4.5M18.5 7V4.5" /><path d="M8.5 7v8.5M15.5 7v8.5" /><path d="M4 18.5h16" /></>,
  "garden-furniture": <><path d="M4.5 15h15" /><path d="M7 15v4M17 15v4" /><path d="M12 7.5v11.5" /><path d="M6.5 7.5a5.5 5.5 0 0 1 11 0Z" /></>,
  shelving: <><rect x="4" y="3" width="16" height="18" rx="1.5" /><path d="M4 9.5h16M4 16h16" /><path d="M7.5 6.8h.01M10.5 6.8h.01M13.5 6.8h.01M9 13.3h.01M12 13.3h.01" /></>,
  // ── alati i DIY ──────────────────────────────────────────────────
  "tools-diy": <><path d="m15 12-8.37 8.37a1 1 0 1 1-3-3L12 9" /><path d="m18 15 3-3" /><path d="m21 12-3 3-3-3" /></>,
  "power-tools": <><rect x="10" y="8.5" width="9" height="4.5" rx="1" /><path d="M10 10.75H6.5" /><path d="M6.5 10.75 5 8.75M6.5 10.75 5 12.75" /><rect x="13" y="13" width="3.5" height="5" rx="1" /><path d="M10.5 13H12" /></>,
  "hand-tools": <><rect x="4" y="5.5" width="7" height="5" rx="1.2" /><rect x="10.5" y="6.8" width="9" height="3" rx="1.4" /><path d="M5.2 10.5 3.8 13" /></>,
  "garden-tools": <><path d="M12 3.5V12" /><path d="M5.5 12.5h13l-2 4.6a4.5 4.5 0 0 1-9 0Z" /></>,
  "measuring-tools": <><rect x="3" y="9.5" width="18" height="5" rx="1.5" /><path d="M6.5 9.5v2.2M9.5 9.5v3M12.5 9.5v2.2M15.5 9.5v3M18.5 9.5v2.2" /></>,
  welding: <><path d="M5 14.5a7 7 0 0 1 14 0v6.5H5Z" /><path d="M8 17h8v4H8Z" /><path d="M19.2 3l.55 1.65 1.65.55-1.65.55L19.2 7.4l-.55-1.65L17 5.2l1.65-.55Z" /></>,
  compressors: <><rect x="4" y="10.5" width="16" height="6" rx="3" /><path d="M12 10.5V8.5" /><circle cx="17.5" cy="7.6" r="1.6" /><path d="M17.5 6v.6M17.5 8.6v.6" /><path d="M8 16.5v3M16 16.5v3" /></>,
  generators: <><rect x="3.5" y="7" width="13" height="10" rx="1.5" /><path d="M6 7V4.5h6V7" /><circle cx="7.5" cy="12" r="1" /><circle cx="7.5" cy="15" r="1" /><path d="M16.5 10.5h4M16.5 13.5h3" /><path d="M10.5 12h6" /></>,
  fasteners: <><path d="m12 3 5.2 3.5v6L12 16l-5.2-3.5v-6Z" /><path d="M10.5 16v5" /><path d="M9.6 18h4.8" /><path d="M9.4 20.5h5.2" /></>,
  "tool-storage": <><rect x="3" y="9" width="18" height="10" rx="2" /><path d="M8.5 9V6a1.5 1.5 0 0 1 1.5-1.5h4A1.5 1.5 0 0 1 15.5 6v3" /><path d="M3 14h18" /></>,
  "workshop-equipment": <><rect x="3.5" y="7" width="17" height="2.5" rx="0.8" /><path d="M6.5 9.5V19M17.5 9.5V19" /><path d="M6.5 15h11" /><path d="M11 9.5v3" /><rect x="9" y="12.5" width="4" height="2.5" rx="0.5" /></>,
  // ── građevinski materijal ────────────────────────────────────────
  "construction-materials": <><rect x="3" y="4" width="18" height="16" rx="1" /><path d="M3 10.5h18M3 17h18" /><path d="M10.5 4v6.5M17 4v6.5M6.5 10.5V17M13.5 10.5V17M10.5 17v3" /></>,
  "building-blocks": <><rect x="3.5" y="14.5" width="8.5" height="5" rx="0.8" /><rect x="12.5" y="14.5" width="8" height="5" rx="0.8" /><rect x="8" y="9.5" width="8" height="5" rx="0.8" /><rect x="10.5" y="4.8" width="3" height="4.7" rx="0.6" /></>,
  insulation: <><rect x="5" y="3.5" width="14" height="17" rx="1.2" /><path d="M8 7.5c1.3-1 2.7-1 4 0s2.7 1 4 0M8 12c1.3-1 2.7-1 4 0s2.7 1 4 0M8 16.5c1.3-1 2.7-1 4 0s2.7 1 4 0" /></>,
  drywall: <><path d="M4.5 3.5h11l4 4v13h-15Z" /><path d="M15.5 3.5v4h4" /><path d="M8 11.5h8M8 15h5" /></>,
  roofing: <><path d="M3.5 20.5V9.5L12 3.5l8.5 6v11" /><path d="M12 3.5V20.5" /><path d="M4.2 12.5h15.6M4.9 16.5h14.2" /></>,
  tiles: <><rect x="3.5" y="3.5" width="17" height="17" rx="1" /><path d="M3.5 12h17M12 3.5v17" /><path d="M7.5 8h.01M16.5 8h.01M7.5 16h.01M16.5 16h.01" /></>,
  flooring: <><rect x="3" y="6" width="18" height="12" rx="1" /><path d="m9.5 6-6.5 12M15.5 6 9 18M21 6l-6.5 12" /></>,
  paints: <><rect x="5.5" y="13.5" width="12" height="4" rx="2" /><path d="M11.5 13.5V6.5" /><path d="M9 6.5h5" /><circle cx="11.5" cy="4.6" r="0.9" /></>,
  "adhesives-sealants": <><rect x="5.5" y="8" width="10" height="8" rx="1.5" /><path d="M15.5 9.5l4 2v1l-4 2" /><path d="M7 10.5h3M7 13.5h3" /><path d="M5.5 16v2.5h3.5" /></>,
  "windows-doors": <><rect x="3.5" y="3" width="17" height="18" rx="1.2" /><path d="M3.5 12h17M12 3v18" /></>,
  "plaster-facade": <><path d="M12 2.5V8" /><path d="M5.5 8h13l3 4.5-2.5 9h-14L2.5 12.5Z" /><path d="M6.5 17.5h11" /></>,
  "plumbing-materials": <><path d="M4 20v-9a5 5 0 0 1 5-5h11" /><path d="M2.5 20h3M20 3.5v5" /></>,
  "electrical-materials": <><rect x="6" y="2.5" width="12" height="19" rx="2" /><circle cx="10" cy="8.5" r="1.4" /><circle cx="14" cy="8.5" r="1.4" /><circle cx="12" cy="16" r="1.2" /></>,
  // ── vrt i okućnica ───────────────────────────────────────────────
  "garden-outdoor": <><circle cx="12" cy="10.5" r="6.5" /><path d="M12 17v4" /><path d="M12 2.5v1.8M12 16.7v1.8M3.5 10.5h1.8M18.7 10.5h1.8M6 5l1.3 1.3M16.7 15.7 18 17M18 5l-1.3 1.3M7.3 15.7 6 17" /></>,
  bbq: <><path d="M4.5 13.5h15a7 7 0 0 1-2.6 5.5l-1.7 1.2H8.8l-1.7-1.2A7 7 0 0 1 4.5 13.5Z" /><path d="M7 20.5l-.6 2M17 20.5l.6 2" /><path d="M12 13.5v2M8 15.5h8" /></>,
  "lawn-mowers": <><path d="M4 14.5h13.5l1.5 3H4Z" /><circle cx="7.5" cy="18" r="2.4" /><circle cx="16" cy="18" r="2.1" /><path d="M12.5 14.5 15.5 8.5" /><path d="M15.5 8.5h4" /><path d="M3.5 20.5h5M13 20.5h7" /></>,
  "plants-seeds": <><path d="M12 21.5v-7.5" /><path d="M12 14c-3.2 0-5.8-1.7-6.8-4.5C8.4 9.4 11 10.7 12 14Z" /><path d="M12 11c0-2.7 1.9-4.6 4.6-4.9.3 2.5-1.5 4.4-4.6 4.9Z" /></>,
  pools: <><rect x="3.5" y="6.5" width="17" height="12" rx="3.5" /><path d="M6.5 11c1.4 1 2.8 1 4.2 0s2.8-1 4.2 0M13 13.5c1.4 1 2.8 1 4.2 0" /><path d="M14.5 6.5V10l3.5 2" /></>,
  greenhouses: <><path d="M4 20.5V9.5L12 3.5l8 6v11" /><path d="M12 3.5V20.5" /><path d="M4 13h16M4 16.5h16M8 20.5V9.5M16 20.5V9.5" /></>,
  firewood: <><circle cx="7.5" cy="17" r="2.9" /><circle cx="7.5" cy="17" r="1.2" /><circle cx="16.5" cy="17" r="2.9" /><circle cx="16.5" cy="17" r="1.2" /><circle cx="12" cy="12.5" r="2.9" /><circle cx="12" cy="12.5" r="1.2" /><path d="M5.5 20h3.5M14.5 20h3.5" /></>,
  irrigation: <><path d="M3.5 20.5h12l1.5-3h-15Z" /><path d="M8.5 17.5V14.5" /><path d="M11.5 17.5V14.5" /><path d="M14.5 14.5h1.2l4.6-3.2" /><path d="M17 11.3c1.1-.3 2.2-.9 3-1.8" /><path d="M6 14.5v-3.5h7v3.5" /></>,
  "outdoor-lighting": <><path d="M12 21.5V10" /><path d="M8.5 10.5h7l-1.3 4.5H9.8Z" /><path d="M12 6.5v-3" /><path d="M9 4.5h6" /><path d="M9 21.5h6" /></>,
  "garden-decor": <><path d="M8.5 12h7l-.8 8.5h-5.4Z" /><path d="M12 12V8.5" /><circle cx="12" cy="5.8" r="2.4" /><path d="M10.5 7.5 8.8 6M13.5 7.5l1.7-1.5" /></>,
  fencing: <><path d="M5 21V9.5M12 21V9.5M19 21V9.5" /><path d="M4 13.5h16M4 17.5h16" /><path d="M5 9.5 4 6.8M12 9.5 11 6.8M19 9.5l-1-2.7" /></>,
  // ── kućanski aparati ─────────────────────────────────────────────
  "home-appliances": <><rect x="5" y="9" width="14" height="11.5" rx="1.5" /><circle cx="8" cy="6.2" r="1.5" /><circle cx="16" cy="6.2" r="1.5" /><path d="M5 13.5h14" /><rect x="8" y="15" width="8" height="4" rx="0.6" /></>,
  "washing-machines": <><rect x="4.5" y="3.5" width="15" height="17" rx="1.8" /><circle cx="12" cy="11" r="4.6" /><path d="M12 6.4v4.6l3.2 3.2" /><circle cx="7.5" cy="6" r="0.8" /><circle cx="9.8" cy="6" r="0.8" /></>,
  refrigerators: <><rect x="4.5" y="3.5" width="15" height="17" rx="1.5" /><path d="M12 3.5v17" /><path d="M8 8.5h.01M8 16.5h.01" /></>,
  "ovens-stoves": <><rect x="4.5" y="9.5" width="15" height="11" rx="1.5" /><circle cx="8.5" cy="6.5" r="1.6" /><circle cx="15.5" cy="6.5" r="1.6" /><circle cx="8.5" cy="2.8" r="1.2" /><circle cx="15.5" cy="2.8" r="1.2" /><path d="M7 13h10" /></>,
  dishwashers: <><rect x="4" y="4.5" width="16" height="15.5" rx="1.5" /><path d="M4 9h16" /><path d="M8.5 12.5c2.2 1.5 4.8 1.5 7 0" /><path d="M6.5 16.5h.01M9.5 16.5h.01M12.5 16.5h.01" /></>,
  "small-appliances": <><rect x="4.5" y="12" width="15" height="5" rx="1.5" /><path d="M8 12V9.5a4 4 0 0 1 8 0V12" /><path d="M9.5 7.5c.8-.7 1.7-.7 2.5 0M13.5 6.8c.8-.7 1.7-.7 2.5 0" /><path d="M10 14.5h.01M13 14.5h.01M16 14.5h.01" /></>,
  "vacuum-cleaners": <><rect x="10.5" y="3.5" width="3" height="9" rx="1.5" /><rect x="6.5" y="15" width="11" height="3.8" rx="1.9" /><path d="M12 12.5v2.7" /><path d="M8.5 18.8v2.7M15.5 18.8v2.7" /><path d="M8 5.5h8" /></>,
  "coffee-machines": <><rect x="6" y="5" width="8.5" height="13.5" rx="1.5" /><path d="M14.5 10h1.5a2.6 2.6 0 0 1 0 5.2h-1.5" /><path d="M10 18.5v2.5" /><path d="M10 21h6" /><path d="M8 3c-.8.8-.8 1.6 0 2.4M12 2.4c-.8.8-.8 1.6 0 2.4" /></>,
  "sewing-machines": <><path d="M4.5 20.5h15" /><path d="M7 20.5V10a2.6 2.6 0 0 1 2.6-2.6h7.4v13.1" /><path d="M17 8v12.5" /><path d="M16 4.5h2.5v3.5H16Z" /><path d="M8.5 13h3" /></>,
  "air-treatment": <><rect x="4.5" y="4" width="12" height="16" rx="3" /><circle cx="10.5" cy="12" r="3.6" /><path d="M10.5 8.4v7.2" /><path d="M17 7.5c2.2 1 3.7 2.6 4.6 4.5-.9 1.9-2.4 3.5-4.6 4.5" /></>,
  // ── grijanje i hlađenje ──────────────────────────────────────────
  "heating-cooling": <><circle cx="12" cy="12" r="8" /><path d="M12 6.5V12" /><path d="m12 12 3 1.8" /><circle cx="12" cy="12" r="1.5" /><path d="M12 4v1.2M20 12h-1.2M4 12h1.2" /></>,
  heaters: <><rect x="4.5" y="7" width="15" height="10" rx="2" /><path d="M4.5 11h15M4.5 14.5h15" /><path d="M7 20.5v-3.5M17 20.5v-3.5" /><path d="M8 4.5c1.3-1.2 2.7-1.2 4 0M14 4.5c1.3-1.2 2.7-1.2 4 0" /></>,
  "air-conditioners": <><rect x="3.5" y="8" width="17" height="6.5" rx="1.5" /><path d="M6.5 11.2h11" /><path d="M12 8v-3" /><path d="M19.5 8.5v3M19.5 11.5c2-.2 3.5-.8 4.5-2" /></>,
  "boilers-water": <><rect x="8.5" y="3.5" width="7" height="16" rx="3.5" /><circle cx="12" cy="9.5" r="1.5" /><path d="M12 13.5v5" /><path d="M10.5 18.5 9.5 21M13.5 18.5l1 2.5" /></>,
  radiators: <><rect x="4.5" y="4.5" width="15" height="13.5" rx="1.5" /><path d="M7 4.5v13.5M10 4.5v13.5M13.5 4.5v13.5M17 4.5v13.5" /><path d="M6 18v3M18 18v3" /></>,
  "fireplaces-stoves": <><rect x="4" y="10" width="16" height="11" rx="1.5" /><path d="M7 21V14a5 5 0 0 1 10 0v7" /><path d="M12 11.5c1.3 1.4 2.6 2.8 2.6 4.6a2.6 2.6 0 0 1-5.2 0c0-1.3.6-2.4 1.4-3.3" /><path d="M3 21h18" /></>,
  "solar-thermal": <><rect x="3.5" y="6" width="17" height="12" rx="1.5" /><path d="M12 6v12M3.5 12h17" /><path d="M12 3v1.5" /><path d="M12 20.5V22" /></>,
  "heat-pumps": <><rect x="4.5" y="8" width="14" height="10" rx="1.8" /><circle cx="11.5" cy="13" r="3.4" /><path d="M11.5 9.6v6.8" /><path d="M18.5 10.5V6h3" /><path d="M17 20.5v-2.5M15.5 20.5h3" /></>,
  // ── ostalo za dom ────────────────────────────────────────────────
  kitchenware: <><path d="M4.5 10.5h15" /><path d="M4.5 10.5v4.5a4.5 4.5 0 0 0 4.5 4.5h2a4.5 4.5 0 0 0 4.5-4.5v-4.5" /><path d="M4.5 8v2.5M19.5 8v2.5" /><path d="M9 5.5c-.8.8-.8 1.6 0 2.4M13 5.5c-.8.8-.8 1.6 0 2.4" /></>,
  "home-textile": <><rect x="3.5" y="5" width="17" height="4.6" rx="1" /><rect x="5" y="9.6" width="14" height="4.6" rx="1" /><rect x="6.5" y="14.2" width="11" height="4.8" rx="1" /><path d="M8 5v4.6M16 9.6v4.6" /></>,
  lighting: <><path d="M9 18.5h6M10 21.5h4" /><path d="M12 2.5a6 6 0 0 0-3.8 10.6c.8.6 1.1 1.3 1.1 2.4h5.4c0-1.1.3-1.8 1.1-2.4A6 6 0 0 0 12 2.5Z" /></>,
  "bathroom-sanitary": <><path d="M4 13.5h16v3a3 3 0 0 1-3 3H7a3 3 0 0 1-3-3Z" /><path d="M4 13.5V10a3 3 0 0 1 3-3h1.5" /><path d="M5.5 7.5 8.5 4.5" /><path d="M11 7.5h.01" /><path d="M6 8.5v1.5" /></>,
  "cleaning-supplies": <><rect x="8" y="11" width="8.5" height="9" rx="2" /><path d="M9.5 11V9h5.5v2" /><rect x="10.5" y="5.5" width="3.5" height="3.5" rx="1" /><path d="M10.5 7H7" /><path d="M6.4 4.8 5 3.6M6.4 4.8H4.6M6.4 4.8l.6-1.8" /></>,
  "home-decor": <><rect x="3.5" y="3.5" width="17" height="17" rx="1.5" /><circle cx="16.5" cy="7.5" r="1.5" /><path d="m5.5 16.5 4.2-5.2 3.4 3.8 2.6-3 3.3 4.4" /><path d="M9 20.5v-4M15 20.5v-4" /></>,
  // ── Moda i ljepota · odjeća ──────────────────────────────────────
  clothing: <><path d="M6.5 3.5 3.5 6.6l2.4 2.3L8 8.4V20.5h8V8.4l2.1.5 2.4-2.3-3-3.1-1.8 1.5a4.7 4.7 0 0 1-5.4 0Z" /></>,
  "men-clothing": <><path d="M6.5 3.5 3.5 6.6l2.4 2.3L8 8.4V20.5h8V8.4l2.1.5 2.4-2.3-3-3.1-1.8 1.5a4.7 4.7 0 0 1-5.4 0Z" /><path d="M9.6 8.8 12 10.6l2.4-1.8" /><path d="M12 10.6V20.5" /></>,
  "women-clothing": <><path d="M9 3.5c1.9 1.5 4.1 1.5 6 0l1.7 3-2.4 1.2-.8 12.8h-3l-.8-12.8L7.3 6.5Z" /></>,
  "kids-clothing": <><path d="M7 3.5 4 6.6l2.2 2L8 8.4V20.5h8V8.4l1.8.2 2.2-2-3-3.1-1.7 1.4a4 4 0 0 1-5.6 0Z" /><path d="M12 8.5v12" /><path d="M12 12h3.5M12 15.5h3.5" /></>,
  "jackets-coats": <><path d="M7 3.5 3.5 7.5l2.4 2 2.1-1.2V20.5h8V8.3l2.1 1.2 2.4-2L17 3.5l-1.6 1.4-3.4-1.4-3.4 1.4Z" /><path d="M12 3.5V20.5" /><path d="M8.5 11h3M8.5 14h3" /></>,
  dresses: <><path d="M9 3.5c1.8 1.4 4.2 1.4 6 0l1.8 3.2-2.6 1.2-.9 12.6h-4.6l-.9-12.6L5.2 6.7Z" /><path d="M10.5 8.2v3M13.5 8.2v3" /></>,
  "pants-jeans": <><path d="M6 3.5h12v17h-4l-1-8h-2l-1 8H6Z" /><path d="M6 9h12" /><path d="M6.8 3.5c-.2 2.4-.2 4.4 0 6" /></>,
  "shirts-blouses": <><path d="M7 3.5 3.5 6.8l2.2 2L8 8V20.5h8V8l2.3.8 2.2-2L17 3.5l-1.7 1.6a4.6 4.6 0 0 1-6.6 0Z" /><path d="M12 6v14.5" /><circle cx="9" cy="10.5" r="0.6" /><circle cx="12" cy="10.5" r="0.6" /><circle cx="15" cy="10.5" r="0.6" /></>,
  underwear: <><path d="M5.5 7.5h13" /><path d="M6 7.5 5 20.5h14L18 7.5" /><path d="M9.5 7.5c.4 1.4 4.6 1.4 5 0" /><path d="M5.5 13.5c2 1 4 1 6.5 1s4.5 0 6.5-1" /></>,
  sportswear: <><path d="M6.5 3.5 3.5 6.6l2.4 2.3L8 8.4V20.5h8V8.4l2.1.5 2.4-2.3-3-3.1-1.8 1.5a4.7 4.7 0 0 1-5.4 0Z" /><path d="M9.5 8.8 12 4.5l2.5 4.3" /></>,
  swimwear: <><path d="M6 8.5c.4-2.7 2.6-4.5 6-4.5s5.6 1.8 6 4.5" /><path d="M6 8.5h12v2.5H6Z" /><path d="M6 15h12l-.8 5.5H6.8Z" /><path d="M12 8.5V11" /></>,
  "wedding-formal": <><path d="M12 3c1.5.9 2.3 2.4 2.3 4.3v.9l4.2 11.3H5.5l4.2-11.3v-.9C9.7 5.4 10.5 3.9 12 3Z" /><path d="M12 8v13M9.5 21h5" /><path d="M10.5 12h3M10.5 15h3" /></>,
  // ── obuća ────────────────────────────────────────────────────────
  shoes: <><path d="M3.5 16.5v-3.4c0-1 .8-1.8 1.8-1.9 2.8-.3 5.2-1.2 7-2.8l1.9 1.1c1.9 1.2 3.1 3 3.5 5.1.2 1 .3 2 .3 2.9v.1H4.5Z" /><path d="M3.5 17.5h15" /></>,
  "men-shoes": <><path d="M4.5 13.5h11.5l2.5-2.5" /><path d="M4.5 13.5v3a2.5 2.5 0 0 0 2.5 2.5h10.5c.6 0 1-.4 1-1v-2.8" /><path d="M8 13.5l.6-1.5h3l.6 1.5" /><path d="M6.5 17h.01M9.5 17h.01M12.5 17h.01M15.5 17h.01" /></>,
  "women-shoes": <><path d="M6.5 17.5c3.5-1 6-2 8.5-4.5 1-1 2.3-1.3 3.5-1.3.4 0 .9.2 1 .7.3 1-.2 2-1.3 3C15.4 18.4 11.5 20 6.5 20H4a1 1 0 0 1 0-2Z" /><path d="M7 20v1.5" /><path d="M8.5 21.5h5" /></>,
  "kids-shoes": <><path d="M5 15.5c1-3.2 3.6-5 6.6-5.5l2-1.2 1.6 1.6c1.5 1 2.4 2.4 2.7 4 .2 1.1.2 2.1.1 3.1h-12Z" /><path d="M5 17.5h12.5" /><path d="M8.5 10l1-2.5" /><path d="M8.5 17.5l1 2.5" /><path d="M12 17.5l-.6-2" /></>,
  sneakers: <><path d="M3.5 15.5c.8-3 3.4-5 6.5-5.7l1.8-1.1 1.8 1.3c1.7 1.2 2.7 3 3.1 5 .2.9.3 1.8.3 2.8h-13Z" /><path d="M4 16.5h13" /><path d="M11.5 9.5l-1 2M13.5 10.5l-1 2" /></>,
  boots: <><path d="M5.5 21V6.5h2.5V15h5V6.5h2.5c1 0 1.8.8 1.8 1.8V21Z" /><path d="M5.5 21h12" /><path d="M9.5 9h3" /></>,
  sandals: <><path d="M6.5 17.5c3 1.2 8 1.2 11 0" /><path d="M8 13.5c2.4 1 5.6 1 8 0" /><path d="M6.5 17.5V9.5M12 17.5V8M17.5 17.5V9.5" /><path d="M12 8c2.8 0 5.5.6 7.5 1.8M12 8c-2.8 0-5.5.6-7.5 1.8" /><path d="M6 10.5l.8 2.6M18 10.5l-.8 2.6" /></>,
  heels: <><path d="M5 21h14" /><path d="M9 21 7.5 12.5 5.8 9.5l2.6-.5.9 3" /><path d="M11.5 12.5l2.4-7.4 2.3.7-2.1 7.2" /><path d="M14.4 5.8l3.1.9.8 2.8-2.7-.3" /></>,
  "work-shoes": <><path d="M4 15.5c.7-3.4 3.3-5.4 6.7-6l1.6-1.3 2.2 1c1.6.9 2.6 2.4 3.1 4.2.3 1 .4 2 .4 3h-14Z" /><path d="M4.5 16.5h13.5" /><path d="M4 17.5c3.5 1.6 8.5 1.6 12 0" /><path d="M10.5 9.5l-1 2.2" /></>,
  "sports-shoes": <><path d="M3.5 16c.7-3.4 3.4-5.5 6.7-6.2l1.8-1.3 1.7 1.4c1.6 1.3 2.5 3.1 2.9 5 .2 1 .3 2 .3 3H4Z" /><path d="M4 17h12.5" /><path d="M12.5 9.5 11.8 13" /><path d="M6 17.5l1-2.5" /></>,
  "shoe-accessories": <><rect x="4" y="13.5" width="10" height="4.5" rx="1.2" /><path d="M14 15.75h4.5" /><path d="M18.5 15.75c1.6-1 2.6-.3 1.8 1-.7 1.2-2 1.5-3.3 1.1" /><path d="M8 13.5v-2" /><path d="M6.8 11.5h2.4" /></>,
  // ── torbe, ljepota, dodaci ───────────────────────────────────────
  bags: <><path d="M3.5 9h17l1.4 11.5H2.1Z" /><path d="M8.5 9V6.8a3.5 3.5 0 0 1 7 0V9" /><path d="M9.5 13h5" /><circle cx="12" cy="16.5" r="0.9" /></>,
  "beauty-cosmetics": <><rect x="9.5" y="10" width="5" height="10.5" rx="1.5" /><path d="M12 4.5c1.8 1.1 2.4 3.2 1.7 5.5h-3.4c-.7-2.3-.1-4.4 1.7-5.5Z" /><path d="M10.8 14h.01M13.2 14h.01" /></>,
  "fashion-accessories": <><path d="M4.5 9h15" /><rect x="3.5" y="9.5" width="5" height="5" rx="1" /><rect x="15.5" y="9.5" width="5" height="5" rx="1" /><path d="M6 11.5h.01M18 11.5h.01" /><path d="M4.5 14.5V20M19.5 14.5V20" /></>,
  sunglasses: <><rect x="2.5" y="8.5" width="7.5" height="5.8" rx="2.8" /><rect x="14" y="8.5" width="7.5" height="5.8" rx="2.8" /><path d="M10 11h4" /><path d="M2.5 9.8 1.2 7.8M21.5 9.8l1.3-2" /><path d="M12.2 11.5l-.4-1.7" /></>,
  workwear: <><path d="M7.5 3.5 4.5 6.8 7.5 9v11.5h3.5v-4.5h2v4.5h3.5V9l3-2.2-3-3.3-1.6 1.3a5 5 0 0 1-6.8 0Z" /><rect x="9.5" y="6.5" width="5" height="3.2" rx="0.7" /></>,
  costumes: <><circle cx="8.5" cy="12" r="4.6" /><circle cx="15.5" cy="12" r="4.6" /><path d="M6.8 12.8h.01M10.2 12.8h.01M13.8 13.2h.01M17.2 13.2h.01" /><path d="M6.5 14.6c1.3.8 2.7.8 4 0" /><path d="M13.5 14.6c1.3.9 2.7.9 4 0" /><path d="M12 3.5l.8 1.7 1.7.8-1.7.8-.8 1.7-.8-1.7-1.7-.8 1.7-.8Z" /></>,
  "jewelry-watches": <><circle cx="12" cy="15.5" r="4.5" /><path d="M12 11l2.2 4H9.8Z" /></>,
  watches: <><path d="M7.5 3.5h9V20.5h-9Z" /><path d="M12 3.5v-1.5M12 22v-1.5" /><circle cx="12" cy="12" r="4.2" /><path d="M12 10.2V12l1.6 1" /></>,
  "gold-jewelry": <><rect x="3.5" y="7.5" width="17" height="9.5" rx="2" /><path d="M3.5 12h17" /><path d="M8 16.5l.5-2.5M11 16.5l.5-2.5M14 16.5l.5-2.5" /><circle cx="19.5" cy="4.5" r="1.3" /></>,
  "silver-jewelry": <><path d="M4.5 10.5c0-3.4 2.9-6 7.5-6s7.5 2.6 7.5 6" /><path d="M12 4.5c-1.8 0-3.4 2.7-3.4 6s1.6 6 3.4 6 3.4-2.7 3.4-6-1.6-6-3.4-6Z" /><circle cx="12" cy="20" r="1.3" /></>,
  rings: <><circle cx="12" cy="14.5" r="5" /><path d="M12 9.5l1.9 3.6h-3.8Z" /><path d="M7 17.5 4.5 21M17 17.5l2.5 3.5" /></>,
  necklaces: <><path d="M5 9.5c1.2-5 12.8-5 14 0" /><path d="M12 13.5l-2.4 3.5 2.4 4 2.4-4Z" /><path d="M12 13.5v-4" /><circle cx="12" cy="7.8" r="1" /></>,
  earrings: <><circle cx="8.5" cy="8.5" r="1.8" /><path d="M8.5 10.3v1.5" /><path d="M6.8 12.5h3.4l-1 5.2a1.9 1.9 0 0 1-1.4 1.6c-1 .3-1.8-.5-1.6-1.6Z" /><circle cx="17" cy="8.5" r="1.3" /><path d="M17 10v4.5" /></>,
  bracelets: <><circle cx="12" cy="14.5" r="5.5" /><circle cx="12" cy="9" r="1" /><circle cx="7.2" cy="12.6" r="0.8" /><circle cx="16.8" cy="12.6" r="0.8" /></>,
  diamonds: <><path d="M6.5 3.5h11l4.5 6-10 11L1.5 9.5Z" /><path d="M11.5 3.5 8.5 9.5l3.5 11 3.5-11-3-6" /><path d="M2.5 9.5h19" /></>,
  "costume-jewelry": <><circle cx="6" cy="9.5" r="1.9" /><circle cx="10.3" cy="6.8" r="1.9" /><circle cx="15.3" cy="6.8" r="1.9" /><circle cx="19.6" cy="10" r="1.9" /><path d="M12.8 8.6V11" /><path d="M12.8 11.5c1.9 0 3.3 1.6 3.3 3.5a3.3 3.3 0 0 1-6.6 0c0-1.9 1.4-3.5 3.3-3.5Z" /></>,
  "watch-straps": <><rect x="8.5" y="2.5" width="7" height="19" rx="2.5" /><circle cx="12" cy="7" r="0.8" /><circle cx="12" cy="11" r="0.8" /><circle cx="12" cy="15" r="0.8" /><path d="M9.5 19h5" /></>,
  // ── Dječja oprema i igračke ──────────────────────────────────────
  "baby-strollers": <><circle cx="6.5" cy="20" r="1.8" /><circle cx="17" cy="20" r="1.8" /><path d="M4.8 18.5 7.5 7h8.5l2.7 8.2" /><path d="M15.5 7 13.5 4h-3.5" /><path d="M12 4V1.8" /><path d="M9.5 13.5h5" /></>,
  "car-seats": <><path d="M7.5 20.5V6.5l1.8-3h5l2.2 4.5 2.5 1.5v2" /><path d="M7.5 6.5H5.5v5" /><path d="M9.3 3.5v17" /><path d="M11 10.5l1.5-1.5M15 12.5l-1.5-1.5" /></>,
  "baby-furniture": <><path d="M4.5 15.5h15v1.8a4.2 4.2 0 0 1-4.2 4.2H8.7a4.2 4.2 0 0 1-4.2-4.2Z" /><path d="M7 15.5v-3.5h10v3.5" /><path d="M7 12 12 6.5 17 12" /><path d="M12 6.5V4" /><path d="M5 21.5h14" /></>,
  "baby-care": <><path d="M9.5 21v-5.5" /><circle cx="13.5" cy="13" r="4.2" /><circle cx="13.5" cy="13" r="1.1" /><path d="M12.3 9.8 11.4 8M15.4 10l1.5-.3M15.5 15.8l1.2 1" /><path d="M11.5 16.5l-1.4.6" /></>,
  "baby-feeding": <><path d="M10 9.5h4v6.8a2 2 0 0 1-2 2 2 2 0 0 1-2-2Z" /><path d="M11.5 9.5V7.5h1v2" /><path d="M11.5 7.5c-1 0-1.8-.7-1.8-1.7 0-1 1.5-1.7 2.3-1.7s2.3.7 2.3 1.7c0 1-.8 1.7-1.8 1.7" /><path d="M8.5 11.5l-1.5.5M15.5 11.5l1.5.5" /></>,
  toys: <><rect x="4.5" y="13.5" width="6.5" height="6.5" rx="1.2" /><rect x="13" y="13.5" width="6.5" height="6.5" rx="1.2" /><rect x="7.5" y="6.5" width="9" height="6.5" rx="1.2" /><path d="M10 10h.01M13 10h.01" /></>,
  "dolls-plush": <><circle cx="9" cy="9.3" r="1.9" /><circle cx="15" cy="9.3" r="1.9" /><circle cx="12" cy="13.5" r="5.6" /><circle cx="10.4" cy="13" r="0.9" /><circle cx="13.6" cy="13" r="0.9" /><path d="M10.5 16.5c1 0.8 2 0.8 3 0" /><path d="M9 5.8l1-2M15 5.8l-1-2" /></>,
  "lego-building": <><rect x="3.5" y="13" width="17" height="7" rx="1.5" /><circle cx="8.2" cy="12" r="2" /><circle cx="15.8" cy="12" r="2" /><circle cx="12" cy="12" r="2" /><path d="M8.2 12v1M15.8 12v1M12 12v1" /></>,
  "remote-models": <><rect x="7" y="3.5" width="10" height="13.5" rx="2.5" /><path d="M12 3.5v2.5" /><path d="M9.5 8.5h5" /><circle cx="9.8" cy="12" r="0.9" /><circle cx="12" cy="12" r="0.9" /><circle cx="14.2" cy="12" r="0.9" /><path d="M8.5 17v4.5M15.5 17v4.5" /><circle cx="12" cy="19.5" r="2.6" /><path d="M12 17.5v4" /></>,
  "puzzles-games": <><rect x="4.5" y="4.5" width="15" height="15" rx="2.5" /><circle cx="9.6" cy="4.5" r="2.1" /><circle cx="19.5" cy="13.5" r="2.1" /><path d="M12 7.5v3M10.5 9h3" /></>,
  "outdoor-toys": <><path d="M5.5 21V9.5l2.5-3h8l2.5 3V21" /><path d="M12 6.5V21" /><path d="M9 14.5h6" /><path d="M3 21h18" /></>,
  "kids-other": <><path d="M12 5.5c-3.3 0-6 2.5-6 5.7 0 2.5 1.6 4.6 3.9 5.4l.8 4.4h2.6l.8-4.4c2.3-.8 3.9-2.9 3.9-5.4 0-3.2-2.7-5.7-6-5.7Z" /><path d="M6 8.5h1.5M8.5 6.8l.8-1.3" /><path d="M18 8.5c-1.2 0-2-.8-2-2s.8-2 2-2 2 .8 2 2-.8 2-2 2Z" /></>,
  // ── Sport, hobi i slobodno vrijeme ───────────────────────────────
  bicycles: <><circle cx="6.5" cy="16.5" r="2.6" /><circle cx="17.5" cy="16.5" r="2.6" /><circle cx="12" cy="15" r="0.9" /><path d="M6.5 16.5 12 15M12 15 17.5 16.5M12 15l-1.5-7.5M12 15l3.5-7.5" /><path d="M12 7.5H14M14 7.5l1 2.5 2.5 1.5" /><path d="M9.5 5.5h3" /><path d="M16 11.5h2.5" /></>,
  "fitness-sport": <><rect x="8.5" y="9.5" width="7" height="5" rx="1.2" /><rect x="4.5" y="7.5" width="3.4" height="9" rx="1.1" /><rect x="16.1" y="7.5" width="3.4" height="9" rx="1.1" /><path d="M12 9.5v5" /></>,
  "music-instruments": <><rect x="3.5" y="6" width="17" height="13.5" rx="1.2" /><path d="M8.5 6v13.5M14 6v13.5M19 6v13.5" /><rect x="6.5" y="6" width="3.5" height="6.5" /><rect x="12" y="6" width="3.5" height="6.5" /><path d="M17.5 6v6.5" /><rect x="17.5" y="6" width="3.5" height="6.5" /></>,
  camping: <><path d="m12 4.5 8.5 14H3.5Z" /><path d="M3.5 18.5h17" /><path d="M12 4.5v14" /><path d="M9.2 18.5c.9-2.5 4.7-2.5 5.6 0" /></>,
  fishing: <><path d="M6.5 12c2.4-3.4 5.8-5.1 10.3-5.6l2.9 2.9c-.2 1-2.1 2.4-2.4 2.6-.5.3-5.1 1.8-8.3.7" /><path d="M2.5 8.5 5.5 12l-3 3.5" /><path d="M8 9.5l1.2 1.2" /><circle cx="15" cy="12" r="0.8" /></>,
  hunting: <><circle cx="12" cy="12" r="7.5" /><circle cx="12" cy="12" r="2.2" /><path d="M12 2.5v2.5M12 19v2.5M2.5 12H5M19 12h2.5" /><path d="M12 6.5c2.8 0 5 2 5.4 4.7" /></>,
  "team-sports": <><circle cx="12" cy="12" r="8.5" /><path d="m12 4.5 2.1 5.3 5.4.4-4.2 3.6 1.4 5.3-4.7-2.9-4.7 2.9 1.4-5.3-4.2-3.6 5.4-.4Z" /></>,
  "water-sports": <><path d="M11.5 2.8c2.9 2.2 4.3 5.1 4 8.4-.2 2.3-1.4 4.4-3.4 5.6" /><path d="M6.8 6.5c1.3-1 2.7-1 4 0M2.8 12.5c1.3-1 2.7-1 4 0M4.8 18.5c1.3-1 2.7-1 4 0" /><path d="M10.5 9.5c.8-.4 1.5-.3 2.2.2" /></>,
  "winter-sports": <><path d="M5 21c.3-5.8.3-11.6-.4-17.5" /><path d="M19 21c-.3-5.8-.3-11.6.4-17.5" /><path d="M4.3 8.5h5.4M14.3 8.5h5.4" /><path d="M8.5 21c.2-5.5.2-11-.3-16.5" /><path d="M15.5 21c-.2-5.5-.2-11 .3-16.5" /></>,
  "racket-sports": <><circle cx="12" cy="7.2" r="5" /><path d="M10.2 11.7 8.6 21h6.8l-1.6-9.3" /><path d="M12 2.2v2.6M9.4 3.9l.9 2.2M14.6 3.9l-.9 2.2" /><path d="M9.4 9.5h5.2" /></>,
  "skate-rollers": <><rect x="3" y="12" width="18" height="3" rx="1.5" /><path d="M7 15v1.8M17 15v1.8" /><circle cx="7" cy="17.8" r="1.7" /><circle cx="17" cy="17.8" r="1.7" /><path d="M7.5 12.5h2M11 12.5h2" /></>,
  // ── Posao i usluge ───────────────────────────────────────────────
  jobs: <><rect x="3.5" y="7.5" width="17" height="12" rx="2" /><path d="M9.5 7.5V6a1.5 1.5 0 0 1 1.5-1.5h2A1.5 1.5 0 0 1 14.5 6v1.5" /><path d="M3.5 12.5h17" /></>,
  "it-jobs": <><path d="m8.5 6.5-5 5.5 5 5.5" /><path d="m15.5 6.5 5 5.5-5 5.5" /></>,
  "construction-jobs": <><path d="M5.5 15.5c0-3.9 2.9-7 6.5-7s6.5 3.1 6.5 7" /><path d="M4 15.5h16v3.5H4Z" /><path d="M9.5 19v2.5M14.5 19v2.5" /></>,
  "sales-jobs": <><circle cx="9" cy="20" r="1.5" /><circle cx="17" cy="20" r="1.5" /><path d="M2.5 4.5h2l2.6 11h10.4l2.1-8H6.4" /><path d="M9.5 12.5h.01" /></>,
  "hospitality-jobs": <><path d="M5.5 18.5v-3.3c-1.6-.8-2.7-2.4-2.7-4.3a5 5 0 0 1 5-5c.6-2 2.3-3.4 4.2-3.4s3.6 1.4 4.2 3.4a5 5 0 0 1 5 5c0 1.9-1.1 3.5-2.7 4.3v3.3" /><path d="M5.5 18.5h13" /></>,
  "administration-jobs": <><rect x="6.5" y="3.5" width="11" height="17" rx="1.8" /><path d="M9.5 3.5V2.5h5v1" /><path d="M9.5 10h5M9.5 13.5h5M9.5 17h3" /></>,
  "delivery-jobs": <><rect x="3" y="6.5" width="9" height="11" rx="1.5" /><path d="M3 10h9" /><path d="M14.5 10.5H21" /><path d="M18 7.5 21 10.5l-3 3" /></>,
  "care-jobs": <><path d="M12 20.5S4.5 15.8 2.7 11.5A4.6 4.6 0 0 1 12 6.8a4.6 4.6 0 0 1 9.3 4.7C19.5 15.8 12 20.5 12 20.5Z" /><path d="M7 11.5h2l1.5-2.5 2 4.5 1.5-2h2.5" /></>,
  "cleaning-jobs": <><path d="M6.5 10.5h11l-.8 9.5H7.3Z" /><path d="M12 3v7.5" /><path d="M10.5 3h3" /><path d="M8.5 10.5 8 20" /><path d="M15.5 10.5l.5 9.5" /></>,
  "education-jobs": <><path d="m12 3.5 9 4.8-9 4.9-9-4.9Z" /><path d="M5.5 11.3v5.2c0 1.6 3 3 6.5 3s6.5-1.4 6.5-3v-5.2" /><path d="M21 8.3v4.7" /></>,
  "medical-jobs": <><path d="M5 3.5v6a4 4 0 0 0 8 0v-6" /><path d="M9 13.5v3a5 5 0 0 0 10 0v-1.5" /><circle cx="19" cy="9.5" r="2.3" /><path d="M12 13.5v1.5" /></>,
  "marketing-jobs": <><path d="M3 10.5v3.5h2.5L12 17.5V6.5L5.5 10.5Z" /><path d="M12 7.5c2.6 1 4.4 2.6 4.8 4.5-.4 1.9-2.2 3.5-4.8 4.5" /><path d="M17.5 9.3c2 .7 3.4 1.9 4 3.7" /></>,
  "other-jobs": <><path d="M6 10.5h.01M6 13.5h.01M6 16.5h.01" /><path d="M12 10.5h.01M12 13.5h.01M12 16.5h.01" /><path d="M18 10.5h.01M18 13.5h.01M18 16.5h.01" /></>,
  services: <><path d="M13.2 7.3a1 1 0 0 0 0 1.4l1.6 1.6a1 1 0 0 0 1.4 0l2.9-2.9a4.6 4.6 0 0 1-6.1 6.1l-5.3 5.3a1.6 1.6 0 0 1-2.3-2.3l5.3-5.3a4.6 4.6 0 0 1 6.1-6.1l-2.9 2.9z" /><circle cx="18.6" cy="5.4" r="2.4" /><path d="M18.6 3v1M18.6 6.8v1M16.2 5.4h1M20 5.4h1" /></>,
  "home-renovation": <><path d="m4.5 8.5 5.5-4.5 5.5 4.5" /><path d="M6 8.5v9h8v-9" /><path d="M10 17.5v-4h4" /><rect x="15.5" y="6" width="5.5" height="3" rx="1.4" /><path d="M18.2 9v5" /></>,
  "cleaning-services": <><path d="M12 2.5v12" /><path d="M12 14.5c-2.8 0-4.8 2-5.2 4.5h10.4c-.4-2.5-2.4-4.5-5.2-4.5Z" /><path d="M12 2.5 10.8 4.2M12 2.5l1.2 1.7M16.5 6l.8-1.8" /></>,
  "transport-services": <><path d="M3 16V8h11.5v8" /><path d="M14.5 11.5H20l1.5 2.2V16h-3" /><circle cx="7" cy="17.6" r="1.7" /><circle cx="17" cy="17.6" r="1.7" /><path d="M8.7 17.6h5.6" /><path d="M5 11h7M5 13.5h5" /></>,
  "repair-services": <><circle cx="6.5" cy="17.5" r="2.3" /><path d="M8.5 15.5 15.8 8.2" /><path d="M15.8 8.2l2-2 .9.9-2 2" /><path d="M6.5 15.5v1.5" /></>,
  "beauty-services": <><circle cx="5.5" cy="6" r="2.5" /><circle cx="5.5" cy="18" r="2.5" /><path d="M7.6 7.6 20 20M7.6 16.4 20 4" /></>,
  "health-services": <><path d="M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17Z" /><path d="M12 8v8M8 12h8" /></>,
  "automotive-services": <><path d="M5.5 12.5 7 8.5h9l1.5 4" /><path d="M5.5 12.5c-.8 0-1.5.6-1.5 1.4v2.1h1.8M18.5 12.5c.8 0 1.5.6 1.5 1.4v2.1h-1.8" /><circle cx="8.5" cy="17" r="1.7" /><circle cx="15.5" cy="17" r="1.7" /><path d="M6.5 20.5v-2.5M17.5 20.5v-2.5" /><path d="M6.5 20.5c0-1-.8-1.5-1.7-1.5M17.5 20.5c0-1 .8-1.5 1.7-1.5" /></>,
  "event-services": <><circle cx="8.5" cy="9.5" r="4.2" /><circle cx="16" cy="11.5" r="3.2" /><path d="M6.5 12.8 3.8 18M5.9 13.1 3.2 17.4M13.4 14.2l-2.4 5.3M14.7 14.6l1.2 4.6" /><path d="M20.5 3.5l.8 1.8 1.8.8-1.8.8-.8 1.8-.8-1.8-1.8-.8 1.8-.8Z" /></>,
  "it-services": <><rect x="3.5" y="4.5" width="13.5" height="10.5" rx="1.2" /><path d="M8 18.5h4.5M10.2 15v3.5" /><path d="M7.5 8 9.5 9.75 7.5 11.5M12.5 8l2 1.75-2 1.75" /><circle cx="20.5" cy="5.5" r="2" /><path d="M20.5 2.8v.8M20.5 7.4v.8M18 5.5h.8M22.2 5.5h.8" /></>,
  "consulting-services": <><path d="M4 20.5h16" /><path d="M6.5 20.5v-6h3v6M12.5 20.5v-9.5h3v9.5M18.5 20.5v-4.5h3v4.5" /><path d="M18.5 6.5v3M18.5 6.5h-3" /><path d="m18.5 3.5-3 3" /></>,
  "photo-video-services": <><path d="m3 8.5 2.2 1v5L3 15.5Z" /><rect x="5.2" y="7" width="10.8" height="10" rx="1.8" /><path d="M16 11.5l5-2.6v6.2l-5-2.6" /></>,
  "other-services": <><path d="M4 9h16M4 15h16" /><circle cx="9" cy="9" r="2.4" /><circle cx="15.5" cy="15" r="2.4" /></>,
  // ── Posao i industrija ───────────────────────────────────────────
  agriculture: <><path d="M12 21.5V8.5" /><path d="M12 8.5c-3 0-4.9-1.9-5.1-4.7 2.7-.2 5.1 1.6 5.1 4.7Z" /><path d="M12 8.5c3 0 4.9-1.9 5.1-4.7-2.7-.2-5.1 1.6-5.1 4.7Z" /><path d="M12 13c-2.6 0-4.3-1.6-4.5-4 2.4-.2 4.5 1.4 4.5 4Z" /><path d="M12 13c2.6 0 4.3-1.6 4.5-4-2.4-.2-4.5 1.4-4.5 4Z" /><path d="M9 21.5h6" /></>,
  tractors: <><circle cx="7.5" cy="16.5" r="3" /><circle cx="16.5" cy="17" r="2.2" /><path d="M5.5 14.5h9.5l2.6 2.5H8.5" /><rect x="10" y="7.5" width="4.5" height="6" rx="0.9" /><path d="M12.2 7.5V4.8" /><path d="M15.5 9.5h1.6l.7-1.6" /></>,
  "agri-attachments": <><path d="M3.5 4.5h14.5" /><path d="M5.5 4.5l1.5 15.5M10 4.5l1.5 15.5M14.5 4.5l1.5 15.5" /><path d="M17.5 12l3-3" /><path d="M17.5 18l3-3" /></>,
  harvesters: <><circle cx="8" cy="16" r="3.4" /><circle cx="17" cy="16.8" r="2" /><path d="M2.5 11h4l2.5 2.5h5l1.5 2.5h-8" /><path d="M2.5 11v5.5H5" /><rect x="11" y="6.5" width="5.5" height="6" rx="0.9" /><path d="M11.5 9.5h4.5" /></>,
  machinery: <><circle cx="9" cy="10" r="4.4" /><path d="M9 3.6v1.8M9 14.6v1.8M4.6 10h1.8M11.6 10h1.8M6 4.8l1.3 1.3M10.7 13.9l1.3 1.3M12 4.8l-1.3 1.3M7.3 13.9 6 15.2" /><circle cx="9" cy="10" r="1.5" /><circle cx="17.5" cy="17.5" r="3.3" /><path d="M17.5 12.4v1.4M17.5 21.2v1.4M12.6 17.5H14M21.2 17.5h1.4M13.9 13.9l1 1M20.2 20.2l1 1M21.2 13.9l-1 1M14.8 20.2l-1 1" /><circle cx="17.5" cy="17.5" r="1.1" /></>,
  excavators: <><rect x="2.5" y="16.5" width="13" height="4" rx="2" /><rect x="7.5" y="9.5" width="6" height="7" rx="1" /><path d="M9 9.5V6.5" /><path d="M13.5 12.5 19 8.5" /><path d="M19 8.5l-2.2 6.5" /><path d="M16.8 15c1.6.4 2.7 1.3 3.1 3" /><path d="M17.5 21.5h7" /></>,
  forklifts: <><rect x="8" y="9" width="9" height="7.5" rx="1" /><circle cx="10.5" cy="18.5" r="1.8" /><circle cx="17" cy="18.5" r="1.8" /><path d="M10 9V6.5" /><path d="M8 12.5h-3M8 9.5h-1.5" /><path d="M9 12.5h4M9 9.5h4" /><path d="M8.5 6.5h3" /><path d="M15 9V6.5" /><path d="M12 12.5h5" /></>,
  "industrial-equipment": <><path d="M3.5 20.5V12h4.5v8.5" /><path d="M11.5 20.5V7h5.5v13.5" /><path d="M11.5 7 8.8 4.5V20.5" /><path d="M17.5 20.5v-9H21" /><path d="M19.2 8.5c-.8.8-.8 1.6 0 2.4M19.2 5c-.8.8-.8 1.6 0 2.4" /></>,
  "business-equipment": <><path d="M6.5 3.5h2.5v9h6v3h-8.5Z" /><path d="M12 15.5v3.5" /><path d="M7.5 21.5c0-1.6 2-2.5 4.5-2.5s4.5.9 4.5 2.5" /><path d="M17.5 3.5v5.5" /><path d="M17.5 5c2.5.7 3.6 1.8 4 3.6" /></>,
  "restaurant-equipment": <><path d="M5.5 3v6.5c0 1.7 1.4 3 3 3v0M8.5 3v9.5" /><path d="M5.5 9.5h3" /><path d="M8.5 12.5V21" /><path d="M14.5 3c-2.6 1.5-2.6 9 0 10.5" /><path d="M14.5 13.5V21" /></>,
  "shop-equipment": <><rect x="3.5" y="5" width="17" height="3.5" rx="1" /><rect x="5" y="8.5" width="14" height="8.5" rx="1.5" /><path d="M7 12h.01M9.5 12h.01M12 12h.01M14.5 12h.01" /><path d="M7 15h.01M9.5 15h.01M12 15h.01M14.5 15h.01" /><path d="M16 8.5V21" /></>,
  woodworking: <><path d="M4 14.5h16" /><path d="M6.5 14.5V19M17.5 14.5V19" /><circle cx="12" cy="8.5" r="3.4" /><path d="M12 5.1v1.5M12 10.4v1.5M8.6 8.5h1.5M13.9 8.5h1.5" /><path d="M12 5.1a3.4 3.4 0 0 1 3.4 3.4" /></>,
  metalworking: <><path d="M4.5 7.5h15v3.2h-15Z" /><path d="M6.5 10.7 8.3 17h7.4l1.8-6.3" /><path d="M6.5 17h11" /><path d="M4 4.5c1.6-.9 3.4-.9 5 0" /><path d="M11 11.5v2.5M14 11.5v2.5" /></>,
  // ── Kućni ljubimci ──────────────────────────────────────────────
  dogs: <><circle cx="12" cy="13.5" r="6.3" /><path d="M7.6 9.3c-1.8-.6-3-.3-3.3 1.2C3.9 12 5.2 12.8 6.8 12.9" /><path d="M16.4 9.3c1.8-.6 3-.3 3.3 1.2.4 1.5-.9 2.3-2.5 2.4" /><path d="M9.6 12.6c-.9 0-1.6-.7-1.6-1.6s.7-1.6 1.6-1.6 1.6.7 1.6 1.6-.7 1.6-1.6 1.6Z" /><path d="M14.4 12.6c-.9 0-1.6-.7-1.6-1.6s.7-1.6 1.6-1.6 1.6.7 1.6 1.6-.7 1.6-1.6 1.6Z" /><path d="M12 14.8c1.7 0 2.8 1 2.8 2.3 0 .8-.6 1.6-2.8 1.6s-2.8-.8-2.8-1.6c0-1.3 1.1-2.3 2.8-2.3Z" /></>,
  cats: <><path d="M9.5 4.8 8 10.5" /><path d="M14.5 4.8 16 10.5" /><circle cx="12" cy="13.8" r="5.8" /><circle cx="9.8" cy="12.8" r="0.9" /><circle cx="14.2" cy="12.8" r="0.9" /><path d="M12 15.6c-1.5 0-2.4.8-2.4 1.8 0 .5.4.9 1.4.9 1 0 1.4-.4 1.4-.9 0-.5.4-.9 1.4-.9 1 0 1.4-.4 1.4-.9 0-1-1-1.8-2.4-1.8Z" /><path d="M4.5 15.8H2.5M5.5 17.8H3.5M19.5 15.8h-2M18.5 17.8h-2" /></>,
  "other-animals": <><path d="M8.5 9.5c0-3 2.4-5.3 5.5-5.3.4 2.6-.9 4.8-2.6 5.9" /><circle cx="10.5" cy="13" r="3.1" /><path d="M11.6 10.9c1-.1 1.9.5 2.1 1.5l2.3 1.4c.7.4.9 1.3.5 2-.4.7-1.3.9-2 .5l-1.9-1.1" /><path d="M12.8 15.5 14 21h-2.5l.8-3.5" /><path d="M13.9 11.5c1.5-.2 2.6-1 3-2.3" /></>,
  "pet-equipment": <><path d="M4.5 9.5h15l-1.1 7.6a2.6 2.6 0 0 1-2.6 2.1H8.2a2.6 2.6 0 0 1-2.6-2.1Z" /><path d="M12 9.5V7" /><circle cx="17.2" cy="3.8" r="1.8" /><path d="M17.2 2c.9 0 1.6.7 1.6 1.6s-.7 1.6-1.6 1.6" /><circle cx="17.2" cy="5.6" r="1.6" /></>,
  "animal-feed": <><path d="M4.5 8.5h15l-1 12h-13Z" /><path d="M8 8.5V6a4 4 0 0 1 8 0v2.5" /><path d="M8.5 13.5c.9 0 .9 1.4 0 1.4M12 13.5c.9 0 .9 1.4 0 1.4M15.5 13.5c.9 0 .9 1.4 0 1.4M10.2 17c.9 0 .9 1.4 0 1.4M13.8 17c.9 0 .9 1.4 0 1.4" /></>,
};

const GLYPH_FALLBACK = <path d="M4 6h16M4 12h10M4 18h13" />;

/** Whether a real curated glyph exists for this category id. */
export function hasCategoryGlyph(id: string): boolean {
  return Object.prototype.hasOwnProperty.call(CATEGORY_GLYPHS, id);
}

export function categoryGlyph(id: string): ReactNode {
  return (
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true">
      {CATEGORY_GLYPHS[id] ?? GLYPH_FALLBACK}
    </svg>
  );
}

export const PIN_GLYPH = (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
    <path d="M12 21s7-5.5 7-11a7 7 0 1 0-14 0c0 5.5 7 11 7 11z" />
    <circle cx="12" cy="10" r="2.5" />
  </svg>
);

export const CHEVRON_GLYPH = (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
    <path d="m9 5 7 7-7 7" />
  </svg>
);

export const BACK_GLYPH = (
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
    <path d="m15 5-7 7 7 7" />
  </svg>
);
