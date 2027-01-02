import SwiftUI
import Testing
import UIKit
@testable import umi_mikan

@MainActor
@Suite(.serialized)
struct CaretVisibilityTests {
    struct InputCase: Sendable {
        let name: String
        let input: @MainActor @Sendable (UITextView) -> Void
    }

    struct OverlapCase: Sendable {
        let name: String
        let visibleBottom: CGFloat
        let keyboardFrame: CGRect
        let want: CGFloat
    }

    @Test(
        "keepsCaretVisible: 画面外にあるカーソルで入力すると見える位置までスクロールする",
        arguments: [
            InputCase(name: "正常系: 改行した時カーソルが見える") { $0.insertText("\n") },
            InputCase(name: "正常系: 日本語を変換中の時カーソルが見える") {
                $0.setMarkedText("にほんご", selectedRange: NSRange(location: 4, length: 0))
            }
        ]
    )
    func keepsCaretVisible(testCase: InputCase) async throws {
        let scene = try #require(UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first)
        let window = UIWindow(windowScene: scene)
        window.rootViewController = UIHostingController(rootView: CaretTestView())
        window.makeKeyAndVisible()
        defer {
            window.endEditing(true)
            window.isHidden = true
        }

        try await waitUntil { findTextView(in: window) != nil }
        let textView = try #require(findTextView(in: window))
        let ancestors = sequence(first: textView as UIView) { $0.superview }.dropFirst()
        let scrollView = try #require(ancestors.lazy.compactMap { $0 as? UIScrollView }.first)
        textView.becomeFirstResponder()
        textView.selectedRange = NSRange(location: textView.text.utf16.count, length: 0)
        // キーボード表示に伴うスクロールが終わってから、カーソルのない先頭へ戻す
        try await Task.sleep(for: .seconds(1))
        scrollView.setContentOffset(.zero, animated: false)
        try #require(!isCaretVisible(textView, in: scrollView))

        testCase.input(textView)

        try await waitUntil { isCaretVisible(textView, in: scrollView) }
        #expect(isCaretVisible(textView, in: scrollView), "\(testCase.name)")
    }

    @Test(
        "keyboardOverlap: 見える範囲の下端がキーボードに隠れている高さを返す",
        arguments: [
            // ツールバー分だけ inset が足りないシート
            OverlapCase(
                name: "正常系: キーボードの上端が見える範囲の下端より上の時その差になる",
                visibleBottom: 494,
                keyboardFrame: CGRect(x: 0, y: 460, width: 390, height: 384),
                want: 34
            ),
            OverlapCase(
                name: "正常系: insetがキーボードを避けている時0になる",
                visibleBottom: 460,
                keyboardFrame: CGRect(x: 0, y: 460, width: 390, height: 384),
                want: 0
            ),
            OverlapCase(
                name: "正常系: キーボードが閉じている時0になる",
                visibleBottom: 810,
                keyboardFrame: CGRect(x: 0, y: 844, width: 390, height: 336),
                want: 0
            ),
            OverlapCase(
                name: "正常系: フローティングキーボードの時0になる",
                visibleBottom: 810,
                keyboardFrame: CGRect(x: 40, y: 400, width: 320, height: 250),
                want: 0
            ),
            OverlapCase(
                name: "正常系: キーボードの通知を受け取っていない時0になる",
                visibleBottom: 810,
                keyboardFrame: .zero,
                want: 0
            )
        ]
    )
    func keyboardOverlap(testCase: OverlapCase) {
        let got = CaretVisibility.keyboardOverlap(
            visibleBottom: testCase.visibleBottom,
            keyboardFrame: testCase.keyboardFrame,
            windowBounds: CGRect(x: 0, y: 0, width: 390, height: 844)
        )
        #expect(got == testCase.want, "\(testCase.name)")
    }

    /// CI の遅いシミュレータでも安定するよう、固定時間ではなく条件を満たすまで待つ
    private func waitUntil(_ condition: () -> Bool) async throws {
        for _ in 0 ..< 50 where !condition() {
            try await Task.sleep(for: .milliseconds(100))
        }
    }

    private func findTextView(in view: UIView) -> UITextView? {
        if let textView = view as? UITextView { return textView }
        return view.subviews.lazy.compactMap { findTextView(in: $0) }.first
    }

    private func isCaretVisible(_ textView: UITextView, in scrollView: UIScrollView) -> Bool {
        guard let position = textView.selectedTextRange?.end else { return false }
        let caret = textView.convert(textView.caretRect(for: position), to: scrollView)
        let visible = scrollView.bounds.inset(by: scrollView.adjustedContentInset)
        return caret.minY >= visible.minY && caret.maxY <= visible.maxY
    }
}

/// 日記の入力欄と同じく、本文の高さまで伸びる TextEditor を ScrollView に入れた画面
private struct CaretTestView: View {
    @State private var text = (1 ... 100).map { "\($0)行目" }.joined(separator: "\n")
    @FocusState private var isFocused: Bool

    var body: some View {
        ScrollView {
            TextEditor(text: $text)
                .focused($isFocused)
                .keepsCaretVisible(isFocused: isFocused)
                .frame(minHeight: 160)
        }
    }
}
