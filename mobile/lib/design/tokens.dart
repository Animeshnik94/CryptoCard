/// Design tokens for CryptoCard.
///
/// Two layers, deliberately separated:
///
///   * `_Primitive` — raw values. Nothing in the app reads these directly.
///   * The semantic classes below — named by *role*, not appearance.
///
/// A widget asks for `AppColors.textSecondary`, never for "grey". That is what
/// makes a palette change a one-file edit instead of a hunt through the tree,
/// and it is why a light theme could be added later without touching a single
/// screen.
library;

import 'package:flutter/widgets.dart';

// ---------------------------------------------------------------------------
// Primitives
// ---------------------------------------------------------------------------

abstract final class _Primitive {
  // The base is not pure black. #000000 against an OLED panel makes the edges
  // of every surface disappear and the UI lose its depth; a few points of
  // lift keeps the layering readable while still reading as "black".
  static const black = Color(0xFF0A0A0A);

  // Elevation ladder. Flat #0A0A0A everywhere would collapse the hierarchy —
  // each step up is a surface that sits closer to the viewer.
  static const elevated1 = Color(0xFF111311);
  static const elevated2 = Color(0xFF161916);
  static const elevated3 = Color(0xFF1C201C);

  // The brand accent, and the two stops of the card gradient.
  static const neon = Color(0xFF00FF9D);
  static const neonDeep = Color(0xFF00D97F);
  static const neonSoft = Color(0xFF5CFFBB);

  static const offWhite = Color(0xFFF2F5F3);
  static const grey400 = Color(0xFF9AA5A0);
  static const grey500 = Color(0xFF6E7A75);
  static const grey600 = Color(0xFF4A5450);

  static const danger = Color(0xFFFF453B);
  static const warning = Color(0xFFFFB020);
}

// ---------------------------------------------------------------------------
// Colours
// ---------------------------------------------------------------------------

abstract final class AppColors {
  /// The page behind everything.
  static const background = _Primitive.black;

  /// Cards, list containers, sheets — in rising order of prominence.
  static const surface = _Primitive.elevated1;
  static const surfaceRaised = _Primitive.elevated2;
  static const surfaceHighest = _Primitive.elevated3;

  /// The accent. Used for the primary action, the active tab, positive
  /// movement and the card face — and deliberately nowhere else. An accent
  /// that appears everywhere stops meaning anything.
  static const accent = _Primitive.neon;
  static const accentDeep = _Primitive.neonDeep;
  static const accentSoft = _Primitive.neonSoft;

  /// Text on top of the accent. Near-black, never white: white on #00FF9D
  /// fails contrast badly.
  static const onAccent = _Primitive.black;

  static const textPrimary = _Primitive.offWhite;
  static const textSecondary = _Primitive.grey400;
  static const textTertiary = _Primitive.grey500;
  static const textDisabled = _Primitive.grey600;

  /// Money movement. Incoming is the accent; outgoing is plain text rather
  /// than red — a normal purchase is not an error, and colouring every
  /// expense red makes the screen shout.
  static const amountPositive = _Primitive.neon;
  static const amountNegative = _Primitive.offWhite;

  static const danger = _Primitive.danger;
  static const warning = _Primitive.warning;

  /// Hairlines. Rendered as translucent white so they sit correctly on any
  /// elevation instead of being tuned per surface.
  static const border = Color(0x14FFFFFF);
  static const borderStrong = Color(0x24FFFFFF);
  static const divider = Color(0x0FFFFFFF);

  /// Fill behind a leading icon in a list row.
  static const iconWell = Color(0x14FFFFFF);
  static const iconWellAccent = Color(0x2200FF9D);

  /// The faint green wash behind the whole app, which is what keeps the
  /// background from reading as flat grey.
  static const ambientGlow = Color(0x1400FF9D);

  static const scrim = Color(0xB3000000);

  /// The card face.
  static const cardGradient = LinearGradient(
    begin: Alignment.topLeft,
    end: Alignment.bottomRight,
    colors: [_Primitive.neonSoft, _Primitive.neon, _Primitive.neonDeep],
    stops: [0.0, 0.45, 1.0],
  );

  /// A frozen card is drained of colour — the state must be obvious at a
  /// glance, without reading a label.
  static const cardGradientFrozen = LinearGradient(
    begin: Alignment.topLeft,
    end: Alignment.bottomRight,
    colors: [Color(0xFF3A4441), Color(0xFF2A322F)],
  );
}

// ---------------------------------------------------------------------------
// Spacing
// ---------------------------------------------------------------------------

/// A 4pt scale. Every gap in the app is one of these values; arbitrary
/// numbers are what make a layout feel subtly wrong.
abstract final class AppSpacing {
  static const xxs = 2.0;
  static const xs = 4.0;
  static const sm = 8.0;
  static const md = 12.0;
  static const lg = 16.0;
  static const xl = 20.0;
  static const xxl = 24.0;
  static const xxxl = 32.0;
  static const huge = 40.0;
  static const giant = 56.0;

  /// Horizontal page padding, consistent across every screen.
  static const page = 20.0;
}

// ---------------------------------------------------------------------------
// Radii
// ---------------------------------------------------------------------------

abstract final class AppRadius {
  static const xs = 8.0;
  static const sm = 12.0;
  static const md = 16.0;
  static const lg = 20.0;
  static const xl = 24.0;
  static const xxl = 28.0;
  static const pill = 999.0;

  static const card = BorderRadius.all(Radius.circular(xl));
  static const panel = BorderRadius.all(Radius.circular(lg));
  static const row = BorderRadius.all(Radius.circular(md));
  static const chip = BorderRadius.all(Radius.circular(pill));
}

// ---------------------------------------------------------------------------
// Typography
// ---------------------------------------------------------------------------

/// Type scale.
///
/// The balance figure is the one piece of hyperbole the design allows: it is
/// the reason the user opened the app. Everything else stays quiet.
///
/// Numbers use tabular figures wherever they can change in place, so a
/// refreshing balance does not jitter as digit widths shift.
abstract final class AppText {
  static const _family = 'Inter';

  static const List<FontFeature> _tabular = [
    FontFeature.tabularFigures(),
  ];

  /// The headline balance.
  static const balance = TextStyle(
    fontFamily: _family,
    fontSize: 44,
    height: 1.05,
    fontWeight: FontWeight.w600,
    letterSpacing: -1.6,
    color: AppColors.textPrimary,
    fontFeatures: _tabular,
  );

  static const displayLarge = TextStyle(
    fontFamily: _family,
    fontSize: 32,
    height: 1.15,
    fontWeight: FontWeight.w600,
    letterSpacing: -0.8,
    color: AppColors.textPrimary,
  );

  /// Screen titles.
  static const titleLarge = TextStyle(
    fontFamily: _family,
    fontSize: 24,
    height: 1.2,
    fontWeight: FontWeight.w600,
    letterSpacing: -0.4,
    color: AppColors.textPrimary,
  );

  static const titleMedium = TextStyle(
    fontFamily: _family,
    fontSize: 17,
    height: 1.3,
    fontWeight: FontWeight.w600,
    letterSpacing: -0.2,
    color: AppColors.textPrimary,
  );

  static const bodyLarge = TextStyle(
    fontFamily: _family,
    fontSize: 15,
    height: 1.4,
    fontWeight: FontWeight.w500,
    color: AppColors.textPrimary,
  );

  static const bodyMedium = TextStyle(
    fontFamily: _family,
    fontSize: 14,
    height: 1.4,
    fontWeight: FontWeight.w400,
    color: AppColors.textSecondary,
  );

  static const bodySmall = TextStyle(
    fontFamily: _family,
    fontSize: 12,
    height: 1.35,
    fontWeight: FontWeight.w400,
    color: AppColors.textTertiary,
  );

  /// Section headers such as "ОБЩИЙ БАЛАНС" — small, wide-tracked, quiet.
  static const overline = TextStyle(
    fontFamily: _family,
    fontSize: 11,
    height: 1.2,
    fontWeight: FontWeight.w500,
    letterSpacing: 1.2,
    color: AppColors.textTertiary,
  );

  /// Amounts inside a list row.
  static const amount = TextStyle(
    fontFamily: _family,
    fontSize: 15,
    height: 1.2,
    fontWeight: FontWeight.w600,
    letterSpacing: -0.2,
    fontFeatures: _tabular,
  );

  static const amountSmall = TextStyle(
    fontFamily: _family,
    fontSize: 13,
    height: 1.2,
    fontWeight: FontWeight.w500,
    fontFeatures: _tabular,
  );

  static const label = TextStyle(
    fontFamily: _family,
    fontSize: 13,
    height: 1.2,
    fontWeight: FontWeight.w500,
    letterSpacing: -0.1,
    color: AppColors.textSecondary,
  );

  static const button = TextStyle(
    fontFamily: _family,
    fontSize: 16,
    height: 1.2,
    fontWeight: FontWeight.w600,
    letterSpacing: -0.2,
  );

  /// The card number. Monospaced so the four groups align exactly.
  static const cardNumber = TextStyle(
    fontFamily: 'JetBrainsMono',
    fontSize: 18,
    height: 1.2,
    fontWeight: FontWeight.w500,
    letterSpacing: 2.0,
    fontFeatures: _tabular,
  );

  static const cardMeta = TextStyle(
    fontFamily: 'JetBrainsMono',
    fontSize: 11,
    height: 1.2,
    fontWeight: FontWeight.w500,
    letterSpacing: 0.6,
  );
}

// ---------------------------------------------------------------------------
// Motion
// ---------------------------------------------------------------------------

/// Durations and curves.
///
/// One duration for everything is the fastest way to make an interface feel
/// cheap. These are graded by how much distance the element travels and how
/// much the user is waiting on it.
abstract final class AppMotion {
  /// A tap acknowledgement — must feel instant.
  static const instant = Duration(milliseconds: 120);

  /// Standard state change: a toggle, a colour, a chip selecting.
  static const quick = Duration(milliseconds: 200);

  /// Something moving across the screen.
  static const normal = Duration(milliseconds: 320);

  /// A full-screen transition.
  static const slow = Duration(milliseconds: 450);

  /// Entering elements decelerate; the eye should catch them settling.
  static const enter = Curves.easeOutCubic;

  /// Exits are faster and accelerate away — a leaving element must not hold
  /// the user up.
  static const exit = Curves.easeInCubic;

  /// Emphasised movement, for a shared-element transition.
  static const emphasised = Curves.easeInOutCubicEmphasized;

  /// Spring for anything the finger is directly driving.
  static const spring = Curves.easeOutBack;

  /// Stagger between consecutive list items on first paint.
  static const stagger = Duration(milliseconds: 40);
}

// ---------------------------------------------------------------------------
// Elevation
// ---------------------------------------------------------------------------

abstract final class AppShadow {
  /// Shadows on a near-black background are nearly invisible, so depth comes
  /// mostly from the surface ladder. These exist only for elements that
  /// genuinely float.
  static const card = <BoxShadow>[
    BoxShadow(color: Color(0x66000000), blurRadius: 24, offset: Offset(0, 8)),
  ];

  static const sheet = <BoxShadow>[
    BoxShadow(color: Color(0x99000000), blurRadius: 40, offset: Offset(0, -8)),
  ];

  /// The card face gets a coloured glow rather than a black shadow — it is
  /// the brightest object on screen and should bleed a little into the page.
  static const accentGlow = <BoxShadow>[
    BoxShadow(color: Color(0x3300FF9D), blurRadius: 32, offset: Offset(0, 12)),
  ];
}

// ---------------------------------------------------------------------------
// Layout constants
// ---------------------------------------------------------------------------

abstract final class AppLayout {
  /// Minimum touch target. Below this, taps start missing — this is the one
  /// number in the file that is not an aesthetic choice.
  static const minTouchTarget = 44.0;

  static const listRowHeight = 64.0;
  static const tabBarHeight = 64.0;

  /// The payment card keeps the ISO/IEC 7810 ID-1 ratio, the same as a real
  /// card in the hand.
  static const cardAspectRatio = 1.586;

  /// Widest the content column ever gets, so the layout does not sprawl on a
  /// tablet or a desktop browser window.
  static const maxContentWidth = 520.0;
}
