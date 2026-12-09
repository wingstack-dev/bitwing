import "./globals.css";
import type { ReactNode } from "react";
import { Inter, JetBrains_Mono } from "next/font/google";
import { Sidebar } from "@/components/Sidebar";
import { CommandK } from "@/components/CommandK";
import { KeyboardNav } from "@/components/KeyboardNav";
import { Toaster } from "@/components/Toasts";
import { AutoRefresh } from "@/components/AutoRefresh";

const inter = Inter({ subsets: ["latin"], variable: "--font-sans" });
const jbMono = JetBrains_Mono({
  subsets: ["latin"],
  variable: "--font-mono-var",
});

export const metadata = {
  title: "Bitwing",
  description: "Durable work ledger for humans and agents",
};

export const viewport = {
  width: "device-width",
  initialScale: 1,
};

export default function RootLayout({ children }: { children: ReactNode }) {
  return (
    <html lang="en">
      <body className={`${inter.variable} ${jbMono.variable}`}>
        <div className="app">
          <Sidebar />
          <div className="app-main">{children}</div>
        </div>
        <CommandK />
        <KeyboardNav />
        <Toaster />
        <AutoRefresh />
      </body>
    </html>
  );
}
