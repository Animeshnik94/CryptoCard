import 'package:cryptocard/data/models.dart';
import 'package:decimal/decimal.dart';
import 'package:flutter_test/flutter_test.dart';

void main() {
  group('Money', () {
    test('parses an amount without going through a double', () {
      final money = Money.fromJson({
        'amount': '105.420000',
        'asset': 'USDC',
        'decimals': 6,
        'formatted': '105.420000 USDC',
      });

      // The exact value survives. Through a double this becomes
      // 105.41999999999999, and every sum built on it is wrong.
      expect(money.amount, Decimal.parse('105.420000'));
      expect(money.amount.toString(), '105.42');
      expect(money.asset, 'USDC');
    });

    test('keeps precision that a double would lose', () {
      final money = Money.fromJson({
        'amount': '0.100000000000000001',
        'asset': 'USDC',
        'decimals': 18,
        'formatted': '',
      });

      expect(money.amount > Decimal.parse('0.1'), isTrue);
    });

    test('compact form trims a crypto amount to four places', () {
      final money = Money.fromJson({
        'amount': '109.359159',
        'asset': 'USDC',
        'decimals': 6,
        'formatted': '109.359159 USDC',
      });

      expect(money.compact, '109.3592 USDC');
    });

    test('fiat keeps its two places', () {
      final money = Money.fromJson({
        'amount': '100.00',
        'asset': 'EUR',
        'decimals': 2,
        'formatted': '100.00 EUR',
      });

      expect(money.compact, '100.00 EUR');
      expect(money.display, '100.00');
    });
  });

  group('Transaction', () {
    Map<String, dynamic> base({
      required String type,
      required String direction,
      String? merchant,
    }) {
      return {
        'id': '11111111-1111-1111-1111-111111111111',
        'type': type,
        'status': 'settled',
        'direction': direction,
        'source_amount': {
          'amount': '109.359159',
          'asset': 'USDC',
          'decimals': 6,
          'formatted': '109.359159 USDC',
        },
        'target_amount': {
          'amount': '100.00',
          'asset': 'EUR',
          'decimals': 2,
          'formatted': '100.00 EUR',
        },
        'fee_total': {
          'amount': '0.814089',
          'asset': 'USDC',
          'decimals': 6,
          'formatted': '0.814089 USDC',
        },
        'created_at': '2026-08-22T12:00:00Z',
        if (merchant != null) 'merchant': {'name': merchant},
      };
    }

    test('an outgoing payment shows the amount that left the wallet', () {
      final tx = Transaction.fromJson(
        base(type: 'card_payment', direction: 'out', merchant: 'Rossmann'),
      );

      expect(tx.isIncoming, isFalse);
      expect(tx.title, 'Rossmann');
      // The user spent USDC, so that is the figure the row shows.
      expect(tx.signedAmount, '-109.3592 USDC');
    });

    test('an incoming deposit shows what arrived', () {
      final tx = Transaction.fromJson(base(type: 'deposit', direction: 'in'));

      expect(tx.isIncoming, isTrue);
      expect(tx.signedAmount, startsWith('+'));
    });

    test('a conversion without a merchant names both assets', () {
      final tx = Transaction.fromJson(
        base(type: 'conversion', direction: 'out'),
      );

      expect(tx.title, 'USDC → EUR');
    });
  });

  group('Quote', () {
    test('expiry is recomputed against the wall clock', () {
      final quote = Quote.fromJson({
        'id': '22222222-2222-2222-2222-222222222222',
        'source_amount': {
          'amount': '109.36',
          'asset': 'USDC',
          'decimals': 6,
          'formatted': '',
        },
        'target_amount': {
          'amount': '100.00',
          'asset': 'EUR',
          'decimals': 2,
          'formatted': '',
        },
        'fee_total': {
          'amount': '0.81',
          'asset': 'USDC',
          'decimals': 6,
          'formatted': '',
        },
        'rate_display': '1 USDC = 0.92 EUR',
        // Already in the past: the server said 30s, but the response took
        // time to arrive, so the client must not trust that number.
        'expires_at':
            DateTime.now().subtract(const Duration(seconds: 5)).toIso8601String(),
        'seconds_remaining': 30,
      });

      expect(quote.liveSecondsRemaining, 0);
      expect(quote.isExpired, isTrue);
    });
  });
}
