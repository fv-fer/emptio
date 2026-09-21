import type { Metadata } from "next";
import Link from "next/link";
import { Bricolage_Grotesque, Inter, JetBrains_Mono } from "next/font/google";
import "./globals.css";
// MapLibre GL styles live app-wide (maps render on the listing detail page
// and the /map browse page); the JS is still only ever loaded client-side
// by the map components themselves.
import "maplibre-gl/dist/maplibre-gl.css";
import { SavedListingsProvider } from "@/components/saved-listings";
import { TopNav } from "@/components/top-nav";
import { VerifyEmailBanner } from "@/components/verify-email-banner";
import {
  BRAND_NAME, BRAND_TAGLINE, FOOTER_NOTICE, FOOTER_SIGN_IN_LINK, HTML_LANG,
  META_DESCRIPTION, META_TITLE,
} from "@emptio/i18n";

const display = Bricolage_Grotesque({ subsets: ["latin"], variable: "--font-next-display" });
const body = Inter({ subsets: ["latin"], variable: "--font-next-body" });
const mono = JetBrains_Mono({ subsets: ["latin"], variable: "--font-next-mono" });

export const metadata: Metadata = {
  title: META_TITLE,
  description: META_DESCRIPTION,
  applicationName: BRAND_NAME,
  // The manifest route (app/manifest.ts) supplies the name and the icons; the
  // theme colour is what colours the browser chrome on a phone.
  manifest: "/manifest.webmanifest",
  openGraph: { title: META_TITLE, description: META_DESCRIPTION, siteName: BRAND_NAME },
  twitter: { card: "summary_large_image", title: META_TITLE, description: META_DESCRIPTION },
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang={HTML_LANG} className={`${display.variable} ${body.variable} ${mono.variable}`}>
      <body className="antialiased">
        <div className="blob b1" aria-hidden="true" />
        <div className="blob b2" aria-hidden="true" />
        {/* One provider for the whole app: a grid of forty cards must draw
            forty hearts from ONE request, and every heart on every page reads
            the same answer. */}
        <SavedListingsProvider>
          <TopNav />
          <VerifyEmailBanner />
          <main id="content" className="container">{children}</main>
        </SavedListingsProvider>
        <footer className="pagefoot">
          <div className="container row-between">
            <span>{FOOTER_NOTICE}<Link href="/auth" className="underline">{FOOTER_SIGN_IN_LINK}</Link></span>
            {/* Deliberately no "built with" line: what a buyer needs from a
                footer is who runs this and how to reach them, not the stack. */}
            <span className="meta">{BRAND_TAGLINE}</span>
          </div>
        </footer>
      </body>
    </html>
  );
}
