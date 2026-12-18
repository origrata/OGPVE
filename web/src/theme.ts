// OGPVE — dark ops console theme for Naive UI.
// Palet: slate gelap (#0B1120/#111827) + operational green (#22C55E) +
// incident red / maintenance amber / info sky. Nilai selaras dengan token CSS
// di style.css supaya komponen Naive dan class custom tampil satu bahasa.
//
// Kontras teks di atas aksen hijau memakai INK gelap (#052E16 >= 4.5:1),
// bukan putih (#22C55E vs putih hanya ~2.3:1).
import type { GlobalThemeOverrides } from 'naive-ui'

export const themeOverrides: GlobalThemeOverrides = {
  common: {
    fontFamily:
      "'Plus Jakarta Sans Variable', system-ui, 'Segoe UI', Roboto, sans-serif",
    fontFamilyMono:
      "'JetBrains Mono Variable', ui-monospace, Consolas, monospace",
    bodyColor: '#0B1120',
    cardColor: '#111827',
    modalColor: '#111827',
    popoverColor: '#16213A',
    tableColor: 'transparent',
    inputColor: '#0B1120',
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
    scrollbarColor: '#334155',
    scrollbarColorHover: '#475569',
    progressRailColor: '#1E293B',
    railColor: '#1E293B',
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
    // Brand: operational green.
    primaryColor: '#22C55E',
    primaryColorHover: '#4ADE80',
    primaryColorPressed: '#16A34A',
    primaryColorSuppl: '#22C55E',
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
    loadingColor: '#22C55E',
  },

  Menu: {
    itemHeight: '40px',
    itemTextColor: '#94A3B8',
    itemTextColorHover: '#E2E8F0',
    itemTextColorActive: '#4ADE80',
    itemTextColorActiveHover: '#4ADE80',
    itemIconColor: '#64748B',
    itemIconColorHover: '#CBD5E1',
    itemIconColorActive: '#22C55E',
    itemIconColorActiveHover: '#22C55E',
    itemColorHover: 'rgba(148, 163, 184, 0.08)',
    itemColorActive: 'rgba(34, 197, 94, 0.1)',
    itemColorActiveHover: 'rgba(34, 197, 94, 0.14)',
    groupTextColor: '#5B6B84',
    arrowColor: '#64748B',
    arrowColorHover: '#CBD5E1',
    arrowColorActive: '#22C55E',
    fontWeightActive: '600',
  },

  Button: {
    // Tombol primary: fill hijau terang + ink gelap (kontras >= 4.5:1).
    textColorPrimary: '#052E16',
    textColorHoverPrimary: '#052E16',
    textColorPressedPrimary: '#052E16',
    textColorFocusPrimary: '#052E16',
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
    colorPrimary: 'rgba(34, 197, 94, 0.12)',
    textColorPrimary: '#4ADE80',
    borderPrimary: 'rgba(34, 197, 94, 0.3)',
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
    fillColor: '#22C55E',
    fillColorSuccess: '#22C55E',
    fillColorInfo: '#38BDF8',
    fillColorWarning: '#F59E0B',
    fillColorError: '#EF4444',
    railColor: '#1E293B',
  },

  Input: {
    color: '#0B1120',
    borderColor: '#2C3A55',
    borderHover: '#3E4E6E',
    borderFocus: '#22C55E',
    boxShadowFocus: '0 0 0 2px rgba(34, 197, 94, 0.2)',
    caretColor: '#22C55E',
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
    stroke: '#22C55E',
  },

  Switch: {
    railColor: '#334155',
    buttonColor: '#E2E8F0',
  },
}