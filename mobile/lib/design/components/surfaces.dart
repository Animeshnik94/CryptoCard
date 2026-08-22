import 'package:flutter/material.dart';

import '../tokens.dart';

/// The green wash behind every screen.
///
/// Without it the background reads as flat dark grey and the whole palette
/// goes lifeless. Two very soft radial gradients — one warm at the top where
/// the balance sits, one cooler at the bottom — give the page a direction of
/// light without ever being visible as a shape.
class AmbientBackground extends StatelessWidget {
  const AmbientBackground({required this.child, super.key});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: const BoxDecoration(color: AppColors.background),
      child: Stack(
        children: [
          const Positioned.fill(
            child: DecoratedBox(
              decoration: BoxDecoration(
                gradient: RadialGradient(
                  center: Alignment(-0.6, -0.9),
                  radius: 1.1,
                  colors: [AppColors.ambientGlow, Colors.transparent],
                ),
              ),
            ),
          ),
          const Positioned.fill(
            child: DecoratedBox(
              decoration: BoxDecoration(
                gradient: RadialGradient(
                  center: Alignment(0.9, 0.7),
                  radius: 1.0,
                  colors: [Color(0x0A00FF9D), Colors.transparent],
                ),
              ),
            ),
          ),
          child,
        ],
      ),
    );
  }
}

/// A raised surface: the container behind a group of rows, a stat block, a
/// panel.
class AppPanel extends StatelessWidget {
  const AppPanel({
    required this.child,
    this.padding = const EdgeInsets.all(AppSpacing.lg),
    this.color = AppColors.surface,
    this.borderRadius = AppRadius.panel,
    this.bordered = true,
    this.onTap,
    super.key,
  });

  final Widget child;
  final EdgeInsetsGeometry padding;
  final Color color;
  final BorderRadius borderRadius;
  final bool bordered;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final panel = DecoratedBox(
      decoration: BoxDecoration(
        color: color,
        borderRadius: borderRadius,
        border: bordered ? Border.all(color: AppColors.border) : null,
      ),
      child: Padding(padding: padding, child: child),
    );

    if (onTap == null) return panel;

    return Material(
      color: Colors.transparent,
      child: InkWell(
        onTap: onTap,
        borderRadius: borderRadius,
        child: panel,
      ),
    );
  }
}

/// The circular well behind a leading icon.
///
/// A bare glyph floating in a list looks unfinished; the well gives it weight
/// and keeps every row's leading edge aligned regardless of icon shape.
class IconWell extends StatelessWidget {
  const IconWell({
    required this.icon,
    this.size = 40,
    this.accent = false,
    this.iconColor,
    this.background,
    super.key,
  });

  final IconData icon;
  final double size;

  /// Tints the well with the brand accent — reserved for incoming money and
  /// for the primary action, so it keeps meaning something.
  final bool accent;

  final Color? iconColor;
  final Color? background;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: size,
      height: size,
      decoration: BoxDecoration(
        color: background ??
            (accent ? AppColors.iconWellAccent : AppColors.iconWell),
        shape: BoxShape.circle,
      ),
      child: Icon(
        icon,
        size: size * 0.45,
        color: iconColor ?? (accent ? AppColors.accent : AppColors.textSecondary),
      ),
    );
  }
}

/// A small-caps section label, optionally with a trailing action.
class SectionHeader extends StatelessWidget {
  const SectionHeader({
    required this.title,
    this.actionLabel,
    this.onAction,
    this.padding = const EdgeInsets.only(
      left: AppSpacing.xs,
      right: AppSpacing.xs,
      bottom: AppSpacing.md,
    ),
    super.key,
  });

  final String title;
  final String? actionLabel;
  final VoidCallback? onAction;
  final EdgeInsetsGeometry padding;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: padding,
      child: Row(
        children: [
          Expanded(child: Text(title, style: AppText.titleMedium)),
          if (actionLabel != null)
            GestureDetector(
              onTap: onAction,
              behavior: HitTestBehavior.opaque,
              child: Padding(
                // Expands the tap area to a usable size without changing the
                // visual position of the label.
                padding: const EdgeInsets.symmetric(
                  horizontal: AppSpacing.sm,
                  vertical: AppSpacing.sm,
                ),
                child: Text(
                  actionLabel!,
                  style: AppText.label.copyWith(color: AppColors.accent),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// A row inside a panel: leading icon, title, subtitle, trailing content.
///
/// This is the workhorse of the whole app — transactions, card actions and
/// settings are all this shape, which is what makes the interface feel like
/// one thing rather than several screens designed separately.
class AppRow extends StatelessWidget {
  const AppRow({
    required this.title,
    this.subtitle,
    this.leading,
    this.trailing,
    this.trailingSubtitle,
    this.onTap,
    this.showChevron = false,
    this.dense = false,
    super.key,
  });

  final String title;
  final String? subtitle;
  final Widget? leading;
  final Widget? trailing;
  final String? trailingSubtitle;
  final VoidCallback? onTap;
  final bool showChevron;
  final bool dense;

  @override
  Widget build(BuildContext context) {
    final content = Padding(
      padding: EdgeInsets.symmetric(
        horizontal: AppSpacing.lg,
        vertical: dense ? AppSpacing.md : AppSpacing.md + 2,
      ),
      child: Row(
        children: [
          if (leading != null) ...[
            leading!,
            const SizedBox(width: AppSpacing.md),
          ],
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  title,
                  style: AppText.bodyLarge,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
                if (subtitle != null) ...[
                  const SizedBox(height: AppSpacing.xxs),
                  Text(
                    subtitle!,
                    style: AppText.bodySmall,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
              ],
            ),
          ),
          if (trailing != null || trailingSubtitle != null) ...[
            const SizedBox(width: AppSpacing.sm),
            Column(
              crossAxisAlignment: CrossAxisAlignment.end,
              mainAxisSize: MainAxisSize.min,
              children: [
                if (trailing != null) trailing!,
                if (trailingSubtitle != null) ...[
                  const SizedBox(height: AppSpacing.xxs),
                  Text(trailingSubtitle!, style: AppText.bodySmall),
                ],
              ],
            ),
          ],
          if (showChevron) ...[
            const SizedBox(width: AppSpacing.sm),
            const Icon(
              Icons.chevron_right_rounded,
              size: 20,
              color: AppColors.textTertiary,
            ),
          ],
        ],
      ),
    );

    if (onTap == null) return content;

    return Material(
      color: Colors.transparent,
      child: InkWell(onTap: onTap, child: content),
    );
  }
}

/// Groups rows into one panel with hairlines between them.
///
/// The dividers are inset past the leading icon so they align with the text
/// column rather than cutting the row in half.
class AppRowGroup extends StatelessWidget {
  const AppRowGroup({
    required this.children,
    this.dividerIndent = AppSpacing.lg,
    super.key,
  });

  final List<Widget> children;
  final double dividerIndent;

  @override
  Widget build(BuildContext context) {
    final rows = <Widget>[];

    for (var i = 0; i < children.length; i++) {
      rows.add(children[i]);
      if (i < children.length - 1) {
        rows.add(Padding(
          padding: EdgeInsets.only(left: dividerIndent),
          child: const Divider(height: 1),
        ));
      }
    }

    return ClipRRect(
      borderRadius: AppRadius.panel,
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: AppColors.surface,
          border: Border.all(color: AppColors.border),
          borderRadius: AppRadius.panel,
        ),
        child: Column(mainAxisSize: MainAxisSize.min, children: rows),
      ),
    );
  }
}

/// A filter chip, as used along the top of the activity screen.
class AppChip extends StatelessWidget {
  const AppChip({
    required this.label,
    required this.selected,
    required this.onTap,
    super.key,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return GestureDetector(
      onTap: onTap,
      behavior: HitTestBehavior.opaque,
      child: AnimatedContainer(
        duration: AppMotion.quick,
        curve: AppMotion.enter,
        padding: const EdgeInsets.symmetric(
          horizontal: AppSpacing.lg,
          vertical: AppSpacing.sm + 2,
        ),
        decoration: BoxDecoration(
          color: selected ? AppColors.accent : AppColors.surfaceRaised,
          borderRadius: AppRadius.chip,
          border: Border.all(
            color: selected ? AppColors.accent : AppColors.border,
          ),
        ),
        child: AnimatedDefaultTextStyle(
          duration: AppMotion.quick,
          style: AppText.label.copyWith(
            color: selected ? AppColors.onAccent : AppColors.textSecondary,
            fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
          ),
          child: Text(label),
        ),
      ),
    );
  }
}

/// A circular action button with a caption, as used under the balance.
class CircleAction extends StatelessWidget {
  const CircleAction({
    required this.icon,
    required this.label,
    required this.onTap,
    this.accent = false,
    super.key,
  });

  final IconData icon;
  final String label;
  final VoidCallback onTap;
  final bool accent;

  @override
  Widget build(BuildContext context) {
    return GestureDetector(
      onTap: onTap,
      behavior: HitTestBehavior.opaque,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 52,
            height: 52,
            decoration: BoxDecoration(
              color: accent ? AppColors.accent : AppColors.surfaceRaised,
              shape: BoxShape.circle,
              border: Border.all(
                color: accent ? AppColors.accent : AppColors.border,
              ),
            ),
            child: Icon(
              icon,
              size: 22,
              color: accent ? AppColors.onAccent : AppColors.textPrimary,
            ),
          ),
          const SizedBox(height: AppSpacing.sm),
          Text(label, style: AppText.bodySmall),
        ],
      ),
    );
  }
}

/// Renders an amount with the sign carrying the colour.
///
/// Incoming money is the accent; outgoing is plain text rather than red. A
/// normal purchase is not an error, and colouring every expense red makes the
/// screen shout at the user about their own spending.
class AmountText extends StatelessWidget {
  const AmountText({
    required this.text,
    required this.positive,
    this.style,
    super.key,
  });

  final String text;
  final bool positive;
  final TextStyle? style;

  @override
  Widget build(BuildContext context) {
    return Text(
      text,
      style: (style ?? AppText.amount).copyWith(
        color: positive ? AppColors.amountPositive : AppColors.amountNegative,
      ),
    );
  }
}

/// A placeholder shimmer for content that has not arrived yet.
///
/// Reserving the final height up front is the point: swapping a spinner for
/// content of a different size makes the whole page jump, which is both ugly
/// and a genuine cause of mis-taps.
class SkeletonBox extends StatefulWidget {
  const SkeletonBox({
    required this.width,
    required this.height,
    this.borderRadius = AppRadius.row,
    super.key,
  });

  final double width;
  final double height;
  final BorderRadius borderRadius;

  @override
  State<SkeletonBox> createState() => _SkeletonBoxState();
}

class _SkeletonBoxState extends State<SkeletonBox>
    with SingleTickerProviderStateMixin {
  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 1200),
  )..repeat(reverse: true);

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    // Respect the platform's reduced-motion setting: a pulsing rectangle is
    // exactly the kind of thing that setting exists to stop.
    final reduceMotion = MediaQuery.disableAnimationsOf(context);

    if (reduceMotion) {
      return _box(0.5);
    }

    return AnimatedBuilder(
      animation: _controller,
      builder: (context, _) => _box(0.35 + _controller.value * 0.3),
    );
  }

  Widget _box(double opacity) {
    return Container(
      width: widget.width,
      height: widget.height,
      decoration: BoxDecoration(
        color: AppColors.surfaceHighest.withValues(alpha: opacity),
        borderRadius: widget.borderRadius,
      ),
    );
  }
}
