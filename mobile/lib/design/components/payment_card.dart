import 'package:flutter/material.dart';

import '../tokens.dart';

/// The card face.
///
/// This is the hero of the product, so it gets the only saturated surface in
/// the app. Everything on it is near-black rather than white: white text on
/// #00FF9D is close to unreadable, while black on it clears WCAG AA
/// comfortably.
///
/// The proportions follow ISO/IEC 7810 ID-1 — the same ratio as the plastic in
/// a wallet — because a payment card at the wrong aspect ratio reads as fake
/// immediately, even to someone who could not say why.
class PaymentCardFace extends StatelessWidget {
  const PaymentCardFace({
    required this.lastFour,
    required this.cardholderName,
    required this.expiry,
    this.brand = 'VISA',
    this.frozen = false,
    this.revealedNumber,
    this.cvv,
    this.onTap,
    super.key,
  });

  final String lastFour;
  final String cardholderName;

  /// Rendered as MM/YY.
  final String expiry;

  final String brand;

  /// A frozen card is drained of colour. The state has to be obvious at a
  /// glance, before any label is read.
  final bool frozen;

  /// The full PAN, present only during a one-time reveal. It is never stored,
  /// never cached and never logged — it arrives from the issuer, is shown, and
  /// is dropped.
  final String? revealedNumber;

  final String? cvv;

  final VoidCallback? onTap;

  bool get _revealed => revealedNumber != null;

  @override
  Widget build(BuildContext context) {
    return GestureDetector(
      onTap: onTap,
      child: AspectRatio(
        aspectRatio: AppLayout.cardAspectRatio,
        child: AnimatedContainer(
          duration: AppMotion.normal,
          curve: AppMotion.enter,
          decoration: BoxDecoration(
            gradient: frozen
                ? AppColors.cardGradientFrozen
                : AppColors.cardGradient,
            borderRadius: AppRadius.card,
            boxShadow: frozen ? AppShadow.card : AppShadow.accentGlow,
          ),
          child: Stack(
            children: [
              const Positioned.fill(child: _CardSheen()),
              Padding(
                padding: const EdgeInsets.all(AppSpacing.xl),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Text(
                          brand,
                          style: AppText.cardMeta.copyWith(
                            fontSize: 15,
                            fontWeight: FontWeight.w700,
                            letterSpacing: 1.4,
                            color: _ink,
                          ),
                        ),
                        const Spacer(),
                        if (frozen)
                          Row(
                            children: [
                              Icon(Icons.ac_unit_rounded, size: 14, color: _ink),
                              const SizedBox(width: AppSpacing.xs),
                              Text(
                                'FROZEN',
                                style: AppText.cardMeta.copyWith(color: _ink),
                              ),
                            ],
                          )
                        else
                          _ContactlessGlyph(color: _ink),
                      ],
                    ),
                    const Spacer(),
                    _number(),
                    const SizedBox(height: AppSpacing.lg),
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.end,
                      children: [
                        Expanded(
                          child: _field(
                            label: 'CARDHOLDER',
                            value: cardholderName.toUpperCase(),
                          ),
                        ),
                        _field(label: 'EXPIRES', value: expiry),
                        if (cvv != null) ...[
                          const SizedBox(width: AppSpacing.lg),
                          _field(label: 'CVV', value: cvv!),
                        ],
                      ],
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Color get _ink => frozen ? AppColors.textPrimary : AppColors.onAccent;

  Widget _number() {
    if (_revealed) {
      return Text(
        _group(revealedNumber!),
        style: AppText.cardNumber.copyWith(color: _ink),
      );
    }

    // Masked form: three groups of bullets, then the real last four. Showing
    // the last four is what lets a user tell two cards apart without ever
    // exposing the number.
    return Row(
      children: [
        Text(
          '••••  ••••  ••••  ',
          style: AppText.cardNumber.copyWith(
            color: _ink.withValues(alpha: 0.7),
            letterSpacing: 1.0,
          ),
        ),
        Text(lastFour, style: AppText.cardNumber.copyWith(color: _ink)),
      ],
    );
  }

  Widget _field({required String label, required String value}) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          label,
          style: AppText.cardMeta.copyWith(
            fontSize: 8,
            color: _ink.withValues(alpha: 0.6),
          ),
        ),
        const SizedBox(height: AppSpacing.xs),
        Text(
          value,
          style: AppText.cardMeta.copyWith(fontSize: 12, color: _ink),
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
      ],
    );
  }

  /// Splits a PAN into groups of four, the way it is embossed.
  static String _group(String pan) {
    final buffer = StringBuffer();
    for (var i = 0; i < pan.length; i++) {
      if (i > 0 && i % 4 == 0) buffer.write('  ');
      buffer.write(pan[i]);
    }
    return buffer.toString();
  }
}

/// A diagonal highlight across the card face.
///
/// Flat colour looks printed; a single soft band suggests a physical surface
/// catching light, which is most of what makes the card feel like an object
/// rather than a coloured rectangle.
class _CardSheen extends StatelessWidget {
  const _CardSheen();

  @override
  Widget build(BuildContext context) {
    return ClipRRect(
      borderRadius: AppRadius.card,
      child: DecoratedBox(
        decoration: BoxDecoration(
          gradient: LinearGradient(
            begin: Alignment.topLeft,
            end: Alignment.bottomRight,
            colors: [
              Colors.white.withValues(alpha: 0.22),
              Colors.white.withValues(alpha: 0.04),
              Colors.transparent,
              Colors.black.withValues(alpha: 0.08),
            ],
            stops: const [0.0, 0.28, 0.55, 1.0],
          ),
        ),
      ),
    );
  }
}

/// The contactless payment mark: four nested arcs.
class _ContactlessGlyph extends StatelessWidget {
  const _ContactlessGlyph({required this.color});

  final Color color;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: 22,
      height: 22,
      child: CustomPaint(painter: _ContactlessPainter(color)),
    );
  }
}

class _ContactlessPainter extends CustomPainter {
  const _ContactlessPainter(this.color);

  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..style = PaintingStyle.stroke
      ..strokeCap = StrokeCap.round
      ..color = color;

    // Arcs open to the right, growing outward from the left edge — the
    // standard EMV contactless mark.
    final centre = Offset(size.width * 0.1, size.height / 2);

    for (var i = 1; i <= 4; i++) {
      final radius = size.width * 0.18 * i;
      paint
        ..strokeWidth = size.width * 0.075
        ..color = color.withValues(alpha: 0.35 + i * 0.16);

      canvas.drawArc(
        Rect.fromCircle(center: centre, radius: radius),
        -0.75, // ~ -43 degrees
        1.5, // ~ 86 degrees of sweep
        false,
        paint,
      );
    }
  }

  @override
  bool shouldRepaint(_ContactlessPainter oldDelegate) =>
      oldDelegate.color != color;
}

/// A compact card row, as shown on the home screen above the transaction list.
class PaymentCardMini extends StatelessWidget {
  const PaymentCardMini({
    required this.lastFour,
    required this.statusLabel,
    this.frozen = false,
    this.onTap,
    super.key,
  });

  final String lastFour;
  final String statusLabel;
  final bool frozen;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: Colors.transparent,
      child: InkWell(
        onTap: onTap,
        borderRadius: AppRadius.panel,
        child: Container(
          padding: const EdgeInsets.all(AppSpacing.md),
          decoration: BoxDecoration(
            color: AppColors.surface,
            borderRadius: AppRadius.panel,
            border: Border.all(color: AppColors.border),
          ),
          child: Row(
            children: [
              Container(
                width: 44,
                height: 30,
                decoration: BoxDecoration(
                  gradient: frozen
                      ? AppColors.cardGradientFrozen
                      : AppColors.cardGradient,
                  borderRadius: BorderRadius.circular(AppRadius.xs),
                ),
              ),
              const SizedBox(width: AppSpacing.md),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      '••••  ••••  ••••  $lastFour',
                      style: AppText.bodyLarge.copyWith(letterSpacing: 0.4),
                    ),
                    const SizedBox(height: AppSpacing.xxs),
                    Text(
                      statusLabel,
                      style: AppText.bodySmall.copyWith(
                        color: frozen
                            ? AppColors.textTertiary
                            : AppColors.accent,
                      ),
                    ),
                  ],
                ),
              ),
              const Icon(
                Icons.chevron_right_rounded,
                size: 20,
                color: AppColors.textTertiary,
              ),
            ],
          ),
        ),
      ),
    );
  }
}
