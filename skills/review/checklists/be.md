# Backend Review Checklist

Purpose: review backend code for API design, error handling, data integrity, scalability, maintainability, and testability.
Report violations only; severity tags are defaults, adjust with justification.

## API Design
- [M][web] RESTful 原則準拠 (または GraphQL ベストプラクティス)
- [H][web] 適切なHTTPステータスコード
- [M][web] 一貫したレスポンス形式 (エラーレスポンス形式含む)
- [M][web] バージョニング戦略
- [L][web] 適切なエンドポイント命名

## Error Handling
- [M] 適切なエラーログ出力
- [C] 機密情報の非露出
- [M] リトライ可能なエラーの明示

## Data Integrity
- [H] 入力バリデーション
- [H] トランザクション管理
- [M] 楽観的/悲観的ロック考慮
- [H] データ整合性制約

## Scalability
- [M] N+1 クエリ問題回避
- [M] 適切なインデックス設計
- [M] キャッシュ戦略
- [M] 非同期処理の適切な使用

## Maintainability
- [M] 適切なレイヤー分離
- [L] ログの適切な粒度

## SQL / データ変換
- [H] CASE の ELSE や結合の取りこぼしで、NULL や想定外の値が実在の区分に入らない
- [H] 1 つの QUALIFY に複数のウィンドウ関数を置いたとき、重複解消が意図どおりに働く
- [H] dbt var や外部の入力を SQL に埋め込む前に、値を検証している
- [H] 一度しか作らない表や作り直せない表（full_refresh=false など）では、今のデータで起きないケースも重大度を下げずに扱い、不変条件を dbt tests で固定している

## Testing Considerations
- [M] ユニットテスト可能な構造
- [L] テストデータ戦略
