# Tài liệu chatbot (knowledge base)

Trang **Tài liệu chatbot** (`/<tenant>/knowledge`, quyền `settings`) là nơi quản lý
tài liệu nghiệp vụ mà bot Zalo dùng để trả lời: chính sách bán hàng, bảo hành,
đổi trả, giao hàng, hướng dẫn sử dụng, quy trình nội bộ...

Để thêm tài liệu mới, tải tệp hoặc dán nội dung trực tiếp trên trang này. Tài
liệu đã chuyển từ Astra vẫn có thể tra cứu và quản lý tại đây.

## Bot đọc tài liệu thế nào

Theo hướng MCP-first: CQA thêm công cụ `search_knowledge` vào MCP server ERP
(`/mcp/erp/<tenant-id>`), cùng chỗ với `search_products`, `lookup_order`... Agent
trong Langflow tự quyết định khi nào gọi.

- Đầu vào: `query` (bắt buộc), `limit` (1-10, mặc định 5).
- Đầu ra: `passages[]` gồm `source` (tên tài liệu), `content`, `score`; nếu không
  có đoạn nào khớp thì `note = "no_matching_documents"`.
- Bot khách (agent token public) chỉ thấy tài liệu **Khách và nhân viên**. Bot
  nội bộ (token private) thấy cả tài liệu **Chỉ nhân viên**.
- Mô tả công cụ (đoạn văn bản agent đọc để biết khi nào tra) là prompt
  **"Tra tài liệu nghiệp vụ (search_knowledge)"** trong AI Engine → Prompt cho
  các tác vụ AI, sửa được, không hard-code.

- **Nhãn chủ đề** (ví dụ `công nợ`, `bảo hành`): mỗi tài liệu có thể gắn tối đa
  20 nhãn khi thêm hoặc trong "Cài đặt tài liệu". Nhãn được chuẩn hoá (chữ
  thường, Unicode NFC, một khoảng trắng) nên gõ "Công Nợ" hay "công nợ" là một.
  Khi lượt chat do một agent chuyên môn có nhãn trả lời (token quyền ký có
  `agent_key` và `knowledge_tags`), `search_knowledge` chỉ tra tài liệu mang ít
  nhất một nhãn đó. Agent không có nhãn, hoặc bot chưa bật agent, tra mọi tài
  liệu tầng đó được đọc như trước. Nhãn đọc từ MySQL lúc tra, đổi nhãn có hiệu
  lực ngay, không cần nhúng lại. Ô "Chỉ tài liệu có nhãn" trong "Thử tra" cho
  xem trước kết quả của một agent có các nhãn đó.

Sau khi deploy, mở node **MCP Tools** trong cả hai flow v2 trên Langflow và làm
mới danh sách tool để agent thấy `search_knowledge`. Mỗi lần sửa mô tả công cụ
trong AI Engine cũng cần làm mới như vậy.

## Chuyển hướng dẫn bảo hành và đổi trả từ prompt

Trợ lý có công cụ `search_knowledge` tra kho này khi được hỏi thông tin về
bảo hành, phí sửa hoặc phụ tùng, đổi hàng, trả hàng hay hoàn tiền. Một thông
báo sản phẩm hỏng hoặc yêu cầu xử lý cụ thể vẫn đi theo luồng tiếp nhận đang
cấu hình trên kênh.

1. Trong **Tài liệu chatbot → Nhập văn bản**, đưa phần chính sách hoặc quy trình
   đã duyệt vào tài liệu riêng theo đối tượng **Khách và nhân viên** hoặc **Chỉ
   nhân viên**. Nếu trợ lý lọc theo nhãn, gắn ít nhất một nhãn mà trợ lý đó dùng.
   Dùng nguồn đã duyệt cho điều kiện, thời hạn, mức phí và ngoại lệ.
2. Dùng **Tìm tài liệu** để kiểm tra với tư cách khách và nhân viên. Xác nhận
   kết quả đúng sản phẩm, đúng đối tượng và đủ căn cứ cho câu hỏi. Với Langflow,
   xác nhận flow của từng tầng có `search_knowledge` trong node MCP Tools.
3. Trong **Agents AI**, mở **Xem prompt cuối cùng** để kiểm tra mục **Trả lời
   dựa trên tài liệu** khi trợ lý có quyền tra tài liệu. Nếu tenant đã tùy chỉnh
   mục này trong **AI Engine**, đối chiếu bản tùy chỉnh với hướng dẫn tra cứu
   mới. Xóa đúng phần nghiệp vụ đã chuyển khỏi prompt của trợ lý, rồi lưu để
   ghi phiên bản. Bản lưu trước có thể đưa lại vào bản soạn trong **Lịch sử
   phiên bản**. Chức năng **Chép lại từ AI Engine** có thể ghi đè prompt đã sửa.
4. Thử hỏi phí cho một sản phẩm cụ thể, điều kiện đổi trả chưa có trong tài liệu
   và một câu riêng về tồn kho trong **Agents AI → Thử**. Kiểm tra lượt hỏi
   chính sách gọi kho tài liệu, câu về tồn kho dùng ERP nếu có quyền và câu thiếu
   nguồn nêu đúng phần cần xác nhận. Kiểm tra cả cấu hình Zalo OA và Zalo cá nhân
   trên môi trường thử.

### Mẫu nội dung để nhập

**Tiêu đề**

Bảo hành, phí sửa chữa, phí phụ tùng và đổi trả

**Nhãn**

bảo hành, đổi trả

**Nội dung**

> Khi khách hỏi cụ thể tiền sửa chữa hoặc tiền phụ tùng trong một yêu cầu bảo
> hành, nêu mức phí đã xác nhận trước. Nếu khách hỏi vì sao trường hợp đó
> không được bảo hành, giải thích theo điều kiện bảo hành áp dụng.
>
> Điều kiện đổi hàng, trả hàng và hoàn tiền phụ thuộc vào chính sách áp dụng
> cho giao dịch. Nếu chưa có nguồn xác nhận mức phí, điều kiện hoặc thời hạn,
> báo rõ thông tin cần kiểm tra.

Mẫu này mô tả cách cung cấp thông tin. Mức phí và điều kiện cụ thể lấy từ
tài liệu đã duyệt cho sản phẩm hoặc giao dịch.

## Lưu trữ

- MySQL là nguồn gốc: `knowledge_documents` (một dòng một tài liệu) và
  `knowledge_chunks` (các đoạn ~1.200 ký tự, gối 200 ký tự).
- Vector: một embedding cho mỗi đoạn, trên cùng kho vector và model embedding
  với trí nhớ khách (`CHAT_MEMORY_VECTOR_STORE`, `CHAT_MEMORY_EMBEDDING_*`),
  trong collection riêng `KNOWLEDGE_ASTRA_COLLECTION` (mặc định `cqa_knowledge`)
  hoặc index Vectorize `KNOWLEDGE_VECTORIZE_INDEX` (mặc định `cqa-knowledge`,
  cần metadata index `tenant_id` và `audience`).
- Kho vector chỉ chứa tài liệu đang bật và chưa lưu trữ, dựng lại được từ MySQL
  bất cứ lúc nào (nút "Lập chỉ mục lại"). Khi tìm, MySQL quyết định đoạn nào
  còn hiệu lực, nên vector cũ sót lại không lọt ra.
- Không có kho vector: bot vẫn tra được bằng tìm theo từ khoá trong MySQL (trang
  hiện cảnh báo).

## Đọc tài liệu: Unstructured

Giống flow cũ, tệp tải lên được đọc bằng **Unstructured** (partition API) khi
đã cấu hình ở AI Engine → thẻ "Đọc tài liệu (Unstructured)": API URL (để trống
= API hosted `https://api.unstructuredapp.io/general/v0/general`, hoặc URL bản
tự host), API key (lưu mã hoá), chiến lược (`auto`, `hi_res`, `fast`,
`ocr_only`) và ngôn ngữ OCR (mặc định `vie,eng`). Có nút kiểm tra kết nối.
Biến môi trường `UNSTRUCTURED_API_URL` / `UNSTRUCTURED_API_KEY` là giá trị dự
phòng khi tenant chưa nhập.

**Unstructured Transform (v2).** Key tạo ở https://transform.unstructured.io
không dùng được với partition API. Với key này nhập API URL
`https://transform.unstructured.io/api/v2` (nhập host hoặc `.../api/v2/parse`
cũng được, CQA tự chuẩn hoá). CQA gọi `POST /api/v2/parse` (`output=elements`,
bảng lấy `table_html`), job dài trả 202 thì tự hỏi lại `/api/v2/jobs/{id}`.
Chiến lược `hi_res`/`ocr_only` dùng profile `best`, còn lại `balanced`; ô ngôn
ngữ bị bỏ qua. Transform chỉ nhận PDF, DOCX, PPTX, PNG, JPG, TIFF, BMP, HEIC;
TXT/MD/CSV/HTML/XLSX vẫn đọc bằng thư viện nội bộ. Nút kiểm tra kết nối chỉ
liệt kê 1 job nên không tốn phí.

- Có Unstructured: đọc được PDF scan, ảnh (PNG/JPG/TIFF...), DOC/PPT/PPTX/XLS,
  EPUB, email; bảng được giữ thành dòng `a | b`; bỏ header/footer/số trang.
- Unstructured lỗi (hết quota, mạng) với loại tệp mà thư viện nội bộ đọc được:
  tự đọc bằng thư viện nội bộ và ghi chú trên tài liệu.
- Chưa cấu hình: thư viện nội bộ (Go) chỉ đọc lớp chữ của PDF/DOCX/XLSX/TXT/
  MD/CSV/HTML, không OCR.
- Việc đọc, chia đoạn và nhúng chạy nền sau khi tải lên; trang tự cập nhật
  trạng thái. Nếu máy chủ khởi động lại giữa chừng, tài liệu chuyển "Lỗi" và
  cần tải lại.

## Nhập từ link: Firecrawl

Trong **AI Engine → Đọc trang web (Firecrawl)**, nhập API key rồi bấm **Lưu**.
CQA mã hoá key theo tenant. Nút **Kiểm tra** xác thực key qua API xem số dư
credit, không chạy scrape. Khi nhập một link, Firecrawl có thể tính credit.

Mở **Tài liệu chatbot → Nhập từ link**, dán URL HTTP(S) công khai và chọn
**Ai được dùng**. Có thể nhập tiêu đề riêng. Nếu để trống, CQA lấy tiêu đề
trang từ Firecrawl hoặc dùng tên miền. Tài liệu lưu link gốc để mở lại khi cần.

CQA gửi URL tới [Firecrawl Scrape v2](https://docs.firecrawl.dev/api-reference/endpoint/scrape)
để lấy Markdown của trang. Việc đọc trang, chia đoạn và lập chỉ mục chạy nền.
Nếu đọc thất bại, kiểm tra key và credit rồi nhập lại link. Khi tài liệu sẵn
sàng, cả hai flow Langflow tra qua công cụ `search_knowledge` theo quyền đã chọn.

## Chia đoạn và nhúng

- Chia đoạn: không dùng model. Cắt theo đoạn văn, ~1.200 ký tự, gối 200 ký tự,
  đoạn dài cắt ở cuối câu.
- Nhúng: dùng cấu hình embedding của trí nhớ khách (`CHAT_MEMORY_EMBEDDING_MODEL`,
  mặc định OpenAI `text-embedding-3-small`, 1536 chiều; key OpenAI của tenant).
  Mỗi đoạn được nhúng kèm tiêu đề tài liệu.

## Thao tác trên trang

- **Tải tài liệu**: PDF (có lớp chữ, PDF scan cần OCR trước), DOCX, XLSX, TXT,
  MD, CSV, HTML; tối đa 20 MB mỗi tệp. Chọn "Ai được dùng".
- **Nhập văn bản**: dán nội dung trực tiếp.
- **Nhập từ link**: đọc nội dung một trang công khai bằng Firecrawl.
- **Chat thử**: xem câu trả lời từ flow Langflow đã cấu hình trong một phiên thử
  riêng, với flow ID và API key được lưu trong AI Engine của tenant. Phiên này
  có quyền tra tài liệu qua CQA. Chủ tài khoản và quản trị viên có thể thử thêm
  flow nội bộ.
- **Tìm tài liệu**: tra trực tiếp các đoạn liên quan và xem điểm khớp. Chọn vai
  trò khách hàng hoặc nhân viên để kiểm tra phạm vi tài liệu.
- **Bật/tắt**: tắt thì bot không dùng nữa (xoá vector), bật lại thì lập chỉ mục lại.
- **Lưu trữ / Khôi phục**: xoá mềm. **Xoá vĩnh viễn** chỉ cho owner/admin và
  chỉ với tài liệu đã lưu trữ.
