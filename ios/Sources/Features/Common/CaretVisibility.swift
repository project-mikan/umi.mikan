import SwiftUI
import UIKit

/// 本文の高さまで伸びる TextEditor では外側の ScrollView がカーソルを追わないため、UIKit 経由でスクロールする
enum CaretVisibility {
    /// カーソルが見える範囲の端に張り付かないよう上下に空ける余白
    static let margin: CGFloat = 24

    /// カーソルが隠れている場合だけ、見える位置まで外側の ScrollView をスクロールする
    @MainActor
    static func scrollToCaret(in textView: UITextView, keyboardScreenFrame: CGRect) {
        guard
            textView.isFirstResponder,
            let caretPosition = textView.selectedTextRange?.end,
            let scrollView = enclosingScrollView(of: textView),
            let window = textView.window
        else {
            return
        }
        // 改行で伸びた入力欄の高さを反映してから位置を測る
        scrollView.layoutIfNeeded()
        let caret = textView.caretRect(for: caretPosition)
        // レイアウト前のカーソル位置は無限大になることがある
        guard caret.minY.isFinite, caret.maxY.isFinite else { return }
        var target = textView.convert(caret, to: scrollView).insetBy(dx: 0, dy: -margin)
        target.size.height += keyboardOverlap(
            visibleBottom: scrollView.convert(scrollView.bounds, to: window).maxY - scrollView.adjustedContentInset.bottom,
            keyboardFrame: window.convert(keyboardScreenFrame, from: window.screen.coordinateSpace),
            windowBounds: window.bounds
        )
        scrollView.scrollRectToVisible(target, animated: false)
    }

    /// シートでは inset にキーボード上のツールバー分が含まれず、その高さだけカーソルが隠れる
    /// - Parameters:
    ///   - visibleBottom: inset から求めた見える範囲の下端（ウィンドウ座標）
    ///   - keyboardFrame: ツールバー込みのキーボードの範囲（ウィンドウ座標）
    static func keyboardOverlap(visibleBottom: CGFloat, keyboardFrame: CGRect, windowBounds: CGRect) -> CGFloat {
        // iPad のフローティングキーボードは画面下端に接しておらず、上端を基準にすると余計にスクロールしてしまう
        let isDocked = keyboardFrame.width >= windowBounds.width && keyboardFrame.maxY >= windowBounds.maxY
        return isDocked ? max(0, visibleBottom - keyboardFrame.minY) : 0
    }

    @MainActor
    private static func enclosingScrollView(of view: UIView) -> UIScrollView? {
        sequence(first: view.superview) { $0?.superview }
            .lazy
            .compactMap { $0 as? UIScrollView }
            .first
    }
}

private struct CaretVisibilityModifier: ViewModifier {
    let isFocused: Bool
    @State private var editingTextView: UITextView?
    @State private var keyboardScreenFrame: CGRect = .zero

    func body(content: Content) -> some View {
        content
            .onReceive(NotificationCenter.default.publisher(for: UITextView.textDidBeginEditingNotification)) { notification in
                editingTextView = notification.object as? UITextView
            }
            .onReceive(NotificationCenter.default.publisher(for: UITextView.textDidEndEditingNotification)) { _ in
                editingTextView = nil
            }
            .onReceive(NotificationCenter.default.publisher(for: UITextView.textDidChangeNotification)) { notification in
                scrollToCaret(in: notification.object as? UITextView)
            }
            // キーボードの表示や日本語入力への切り替えで見える範囲が狭くなった時にも合わせる
            .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidChangeFrameNotification)) { notification in
                keyboardScreenFrame = notification.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect ?? .zero
                scrollToCaret(in: editingTextView)
            }
    }

    private func scrollToCaret(in textView: UITextView?) {
        guard isFocused, let textView else { return }
        // 入力内容が SwiftUI のレイアウトに反映されるのを待つ
        DispatchQueue.main.async {
            CaretVisibility.scrollToCaret(in: textView, keyboardScreenFrame: keyboardScreenFrame)
        }
    }
}

extension View {
    /// ScrollView 内の TextEditor に付けると、入力中のカーソルが常に見える位置に保たれる
    func keepsCaretVisible(isFocused: Bool) -> some View {
        modifier(CaretVisibilityModifier(isFocused: isFocused))
    }
}
