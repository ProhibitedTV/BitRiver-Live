"use client";

import { QRCodeSVG } from "qrcode.react";

type DonationQRCodeProps = {
  value: string;
  label: string;
  size?: number;
};

export function DonationQRCode({ value, label, size = 128 }: DonationQRCodeProps) {
  return (
    <QRCodeSVG
      value={value}
      size={size}
      level="M"
      marginSize={4}
      bgColor="#ffffff"
      fgColor="#000000"
      role="img"
      aria-label={label}
      focusable="false"
      className="donation-item__qr-code"
    />
  );
}
