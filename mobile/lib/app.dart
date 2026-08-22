import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'design/components/surfaces.dart';
import 'design/theme.dart';
import 'design/tokens.dart';
import 'features/activity/activity_screen.dart';
import 'features/auth/welcome_screen.dart';
import 'features/card/card_screen.dart';
import 'features/home/home_screen.dart';
import 'state/providers.dart';

class CryptoCardApp extends StatelessWidget {
  const CryptoCardApp({super.key});

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      title: 'CryptoCard',
      debugShowCheckedModeBanner: false,
      theme: AppTheme.build(),
      themeMode: ThemeMode.dark,
      scrollBehavior: const NoGlowScrollBehavior(),
      builder: (context, child) {
        // Pin the text scale to a sane range. A payment card and a balance
        // figure genuinely break above ~1.3, and silently ignoring the
        // system setting entirely would be worse — this meets it halfway.
        final media = MediaQuery.of(context);
        return MediaQuery(
          data: media.copyWith(
            textScaler: media.textScaler.clamp(
              minScaleFactor: 0.9,
              maxScaleFactor: 1.3,
            ),
          ),
          child: child!,
        );
      },
      home: const _Root(),
    );
  }
}

/// Chooses between the signed-out and signed-in trees.
class _Root extends ConsumerWidget {
  const _Root();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final auth = ref.watch(authProvider);

    return switch (auth) {
      // Held on the splash until the stored session resolves, so a returning
      // user never sees the sign-in screen flash past.
      AuthUnknown() => const _Splash(),
      AuthSignedOut() => WelcomeScreen(message: auth.message),
      AuthSignedIn() => const HomeShell(),
    };
  }
}

class _Splash extends StatelessWidget {
  const _Splash();

  @override
  Widget build(BuildContext context) {
    return const AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        body: Center(
          child: SizedBox(
            width: 28,
            height: 28,
            child: CircularProgressIndicator(strokeWidth: 2),
          ),
        ),
      ),
    );
  }
}

/// The signed-in shell: three tabs with a persistent bar.
class HomeShell extends StatefulWidget {
  const HomeShell({super.key});

  @override
  State<HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<HomeShell> {
  int _index = 0;

  /// Each tab keeps its own navigator state and scroll position, so switching
  /// away and back does not reset the list the user was reading.
  late final List<Widget> _tabs = const [
    HomeScreen(),
    CardScreen(),
    ActivityScreen(),
  ];

  @override
  Widget build(BuildContext context) {
    return AmbientBackground(
      child: Scaffold(
        backgroundColor: Colors.transparent,
        extendBody: true,
        body: IndexedStack(index: _index, children: _tabs),
        bottomNavigationBar: AppTabBar(
          index: _index,
          onChanged: (value) => setState(() => _index = value),
        ),
      ),
    );
  }
}

/// The bottom bar.
///
/// Three destinations, which is the whole app: hold, spend, review. A fourth
/// would mean something is not earning its place.
class AppTabBar extends StatelessWidget {
  const AppTabBar({required this.index, required this.onChanged, super.key});

  final int index;
  final ValueChanged<int> onChanged;

  static const _items = [
    (icon: Icons.home_rounded, label: 'Home'),
    (icon: Icons.credit_card_rounded, label: 'Card'),
    (icon: Icons.access_time_rounded, label: 'Activity'),
  ];

  @override
  Widget build(BuildContext context) {
    final bottomInset = MediaQuery.viewPaddingOf(context).bottom;

    return Container(
      padding: EdgeInsets.only(
        left: AppSpacing.page,
        right: AppSpacing.page,
        top: AppSpacing.md,
        // Sits above the home indicator rather than under it.
        bottom: AppSpacing.md + bottomInset,
      ),
      decoration: const BoxDecoration(
        color: Color(0xF00A0A0A),
        border: Border(top: BorderSide(color: AppColors.border)),
      ),
      child: Row(
        mainAxisAlignment: MainAxisAlignment.spaceEvenly,
        children: [
          for (var i = 0; i < _items.length; i++)
            _TabButton(
              icon: _items[i].icon,
              label: _items[i].label,
              selected: i == index,
              onTap: () => onChanged(i),
            ),
        ],
      ),
    );
  }
}

class _TabButton extends StatelessWidget {
  const _TabButton({
    required this.icon,
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final IconData icon;
  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Expanded(
      child: GestureDetector(
        onTap: onTap,
        behavior: HitTestBehavior.opaque,
        // A *minimum*, not a fixed height. 44pt is the accessibility floor for
        // a touch target, and pinning the box to exactly that clipped the
        // label — worse still once the system text scale went above 1.0, which
        // this app allows up to 1.3.
        child: ConstrainedBox(
          constraints: const BoxConstraints(
            minHeight: AppLayout.minTouchTarget,
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              AnimatedContainer(
                duration: AppMotion.quick,
                curve: AppMotion.enter,
                padding: const EdgeInsets.symmetric(
                  horizontal: AppSpacing.lg,
                  vertical: AppSpacing.xs + 2,
                ),
                decoration: BoxDecoration(
                  // The selected tab gets a filled pill; the others stay bare.
                  color: selected ? AppColors.accent : Colors.transparent,
                  borderRadius: AppRadius.chip,
                ),
                child: Icon(
                  icon,
                  size: 20,
                  color: selected ? AppColors.onAccent : AppColors.textTertiary,
                ),
              ),
              const SizedBox(height: AppSpacing.xs),
              AnimatedDefaultTextStyle(
                duration: AppMotion.quick,
                style: AppText.bodySmall.copyWith(
                  fontSize: 10,
                  color: selected ? AppColors.textPrimary : AppColors.textTertiary,
                  fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
                ),
                child: Text(label),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
