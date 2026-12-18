// OGPVE — dark ops console theme for Naive UI.
// Palet: harbor blue (#0C1526/#111E36) + aksen brand teal telemetri (#2DD4BF)
// untuk elemen interaktif; hijau (#22C55E) khusus status OK/running, merah
// insiden, amber maintenance, sky info. Nilai selaras dengan token CSS di
// style.css supaya komponen Naive dan class custom tampil satu bahasa.
//
// Kontras teks di atas aksen teal memakai INK gelap (#042F2E >= 4.5:1),
// bukan putih (#2DD4BF vs putih hanya ~1.9:1).
import type { GlobalThemeOverrides } from 'naive-ui'

export const themeOverrides: GlobalThemeOverrides = {
  common: {
    fontFamily:
      "'Plus Jakarta Sans Variable', system-ui, 'Segoe UI', Roboto, sans-serif",
    fontFamilyMono:
      "'JetBrains Mono Variable', ui-monospace, Consolas, monospace",
    bodyColor: '#0C1526',
    cardColor: '#111E36',
    modalColor: '#111E36',
    popoverColor: '#1A2A47',
    tableColor: 'transparent',
    inputColor: '#0C1526',
    tabColor: 'transparent',
    actionColor: 'rgba(148, 163, 184, 0.1)',
    hoverColor: 'rgba(148, 163, 184, 0.08)',
    textColorBase: '#E2E8F0',
    textColor1: '#F8FAFC',
    textColor2: '#CBD5E1',
    textColor3: '#94A3B8',
    textColorDisabled: '#475569',
    placeholderColor: '#64748B',
    placeholderColorDisabled: '#3E4C63',
    iconColor: '#94A3B8',
    iconColorHover: '#CBD5E1',
    iconColorPressed: '#F8FAFC',
    iconColorDisabled: '#475569',
    dividerColor: 'rgba(148, 163, 184, 0.14)',
    borderColor: '#334155',
    scrollbarColor: '#2E4A75',
    scrollbarColorHover: '#3E5A87',
    progressRailColor: '#1A2A47',
    railColor: '#1A2A47',
    buttonColor2: 'rgba(148, 163, 184, 0.1)',
    buttonColor2Hover: 'rgba(148, 163, 184, 0.16)',
    buttonColor2Pressed: 'rgba(148, 163, 184, 0.22)',
    inputColorDisabled: '#0E1526',
    boxShadow1: '0 1px 2px rgba(0, 0, 0, 0.4)',
    boxShadow2: '0 4px 14px rgba(0, 0, 0, 0.45)',
    boxShadow3: '0 14px 36px rgba(0, 0, 0, 0.55)',
    borderRadius: '8px',
    borderRadiusSmall: '6px',
    fontSize: '14px',
    // Brand: teal telemetri (interaksi). Hijau di bawah tetap khusus status OK.
    primaryColor: '#2DD4BF',
    primaryColorHover: '#5EEAD4',
    primaryColorPressed: '#14B8A6',
    primaryColorSuppl: '#2DD4BF',
    infoColor: '#38BDF8',
    infoColorHover: '#7DD3FC',
    infoColorPressed: '#0EA5E9',
    infoColorSuppl: '#38BDF8',
    successColor: '#16A34A',
    successColorHover: '#22C55E',
    successColorPressed: '#15803D',
    successColorSuppl: '#16A34A',
    warningColor: '#F59E0B',
    warningColorHover: '#FBBF24',
    warningColorPressed: '#D97706',
    warningColorSuppl: '#F59E0B',
    errorColor: '#DC2626',
    errorColorHover: '#EF4444',
    errorColorPressed: '#B91C1C',
    errorColorSuppl: '#DC2626',
  },

  Card: {
    borderColor: 'rgba(148, 163, 184, 0.14)',
    titleTextColor: '#F8FAFC',
  },

  DataTable: {
    thColor: 'rgba(148, 163, 184, 0.05)',
    thTextColor: '#94A3B8',
    thFontWeight: '600',
    tdColor: 'transparent',
    tdTextColor: '#CBD5E1',
    borderColor: 'rgba(148, 163, 184, 0.1)',
    rowColorHover: 'rgba(148, 163, 184, 0.06)',
    rowColorStriped: 'rgba(148, 163, 184, 0.03)',
    loadingColor: '#2DD4BF',
  },

  Menu: {
    itemHeight: '40px',
    itemTextColor: '#94A3B8',
    itemTextColorHover: '#E2E8F0',
    itemTextColorActive: '#5EEAD4',
    itemTextColorActiveHover: '#5EEAD4',
    itemIconColor: '#64748B',
    itemIconColorHover: '#CBD5E1',
    itemIconColorActive: '#2DD4BF',
    itemIconColorActiveHover: '#2DD4BF',
    itemColorHover: 'rgba(148, 163, 184, 0.08)',
    itemColorActive: 'rgba(45, 212, 191, 0.1)',
    itemColorActiveHover: 'rgba(45, 212, 191, 0.15)',
    groupTextColor: '#8CA0C2',
    arrowColor: '#64748B',
    arrowColorHover: '#CBD5E1',
    arrowColorActive: '#2DD4BF',
    fontWeightActive: '600',
  },

  Button: {
    // Tombol primary: fill teal terang + ink gelap (kontras >= 4.5:1).
    textColorPrimary: '#042F2E',
    textColorHoverPrimary: '#042F2E',
    textColorPressedPrimary: '#042F2E',
    textColorFocusPrimary: '#042F2E',
    // Tombol warning (amber) juga memakai ink gelap.
    textColorWarning: '#451A03',
    textColorHoverWarning: '#451A03',
    textColorPressedWarning: '#451A03',
    textColorFocusWarning: '#451A03',
    // Tombol ghost/tertier di atas surface gelap.
    textColorGhost: '#CBD5E1',
    textColorGhostHover: '#F8FAFC',
    textColorGhostPressed: '#F8FAFC',
  },

  Tag: {
    color: 'rgba(148, 163, 184, 0.1)',
    textColor: '#CBD5E1',
    border: 'rgba(148, 163, 184, 0.18)',
    colorPrimary: 'rgba(45, 212, 191, 0.12)',
    textColorPrimary: '#5EEAD4',
    borderPrimary: 'rgba(45, 212, 191, 0.3)',
    colorInfo: 'rgba(56, 189, 248, 0.12)',
    textColorInfo: '#7DD3FC',
    borderInfo: 'rgba(56, 189, 248, 0.3)',
    colorSuccess: 'rgba(34, 197, 94, 0.12)',
    textColorSuccess: '#4ADE80',
    borderSuccess: 'rgba(34, 197, 94, 0.3)',
    colorWarning: 'rgba(245, 158, 11, 0.12)',
    textColorWarning: '#FBBF24',
    borderWarning: 'rgba(245, 158, 11, 0.3)',
    colorError: 'rgba(239, 68, 68, 0.12)',
    textColorError: '#F87171',
    borderError: 'rgba(239, 68, 68, 0.3)',
  },

  Progress: {
    fillColor: '#2DD4BF',
    fillColorSuccess: '#22C55E',
    fillColorInfo: '#38BDF8',
    fillColorWarning: '#F59E0B',
    fillColorError: '#EF4444',
    railColor: '#1A2A47',
  },

  Input: {
    color: '#0C1526',
    borderColor: '#2A3F66',
    borderHover: '#3E5A87',
    borderFocus: '#2DD4BF',
    boxShadowFocus: '0 0 0 2px rgba(45, 212, 191, 0.2)',
    caretColor: '#2DD4BF',
    placeholderColor: '#64748B',
  },

  Divider: {
    color: 'rgba(148, 163, 184, 0.14)',
  },

  Empty: {
    descriptionTextColor: '#64748B',
    titleTextColor: '#94A3B8',
  },

  Spin: {
    stroke: '#2DD4BF',
  },

  Switch: {
    railColor: '#2E4A75',
    buttonColor: '#E2E8F0',
  },
}