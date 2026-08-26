import type { Metadata } from "next";
import Link from "next/link";
import { Bricolage_Grotesque, Inter, JetBrains_Mono } from "next/font/google";
import "./globals.css";
import { TopNav } from "@/components/top-nav";
import {
  BRAND_NAME, FOOTER_NOTICE, FOOTER_SIGN_IN_LINK, HTML_LANG,
  META_DESCRIPTION, META_TITLE,
} from "@emptio/i18n";

const display = Bricolage_Grotesque({ subsets: ["latin"], variable: "--font-next-display" });
const body = Inter({ subsets: ["latin"], variable: "--font-next-body" });
const mono = JetBrains_Mono({ subsets: ["latin"], variable: "--font-next-mono" });

export const metadata: Metadata = {
  title: META_TITLE,
  description: META_DESCRIPTION,
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang={HTML_LANG} className={`${display.variable} ${body.variable} ${mono.variable}`}>
      <body className="min-h-dvh antialiased">
        <TopNav />
        <main className="mx-auto max-w-6xl px-6 py-10">{children}</main>
        <footer className="border-t border-bdr py-8 text-center text-sm text-muted">
          {FOOTER_NOTICE}
          <Link href="/auth" className="underline">{FOOTER_SIGN_IN_LINK}</Link>
        </footer>
      </body>
    </html>
  );
}
