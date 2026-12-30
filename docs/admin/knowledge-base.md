# Tài liệu chatbot và sản phẩm

Mở **Tài liệu chatbot** bằng quyền **Knowledge · Xem**. Muốn thêm hoặc sửa nội dung cần **Knowledge · Sửa**. Trang này có ba khu vực.

| Khu vực | Nên đưa gì vào đây? |
| --- | --- |
| **Tài liệu chung** | Chính sách đổi trả, bảo hành, hướng dẫn giao hàng và quy trình dành riêng cho nhân viên |
| **Sản phẩm** | Ghi chú tư vấn, trang sản phẩm và ảnh gắn với đúng dòng hàng trong ERP |
| **Google Drive** | [Kho ghi chú Markdown](/admin/drive-knowledge) cho Hỏi CQA, trợ lý riêng và [nhân viên hỏi trên Zalo](/admin/drive-knowledge#hoi-tren-zalo), [train được bằng chat](/admin/drive-knowledge#train-bang-chat). Chỉ Owner và Admin thấy tab quản trị này. |

## Đưa một chính sách vào sử dụng

1. Trong **Tài liệu chung**, chọn **Tải tài liệu**, **Nhập văn bản** hoặc **Nhập từ link**. Đặt tiêu đề dễ nhận biết, ví dụ “Đổi trả hàng lỗi”.
2. Kiểm tra **Ai được dùng**. Chọn **Chỉ nhân viên** cho hướng dẫn nội bộ. Dùng **Khách và nhân viên** khi nội dung được phép trả lời khách.
3. Gắn nhãn nếu agent chỉ tra một số chủ đề. Chờ tài liệu xử lý xong và kiểm tra trạng thái đang bật.
4. Ở khung **Tra nhanh đoạn tài liệu** cạnh danh sách, chọn vai trò, thử câu “Hàng lỗi được đổi trong bao lâu?” và đọc đoạn khớp. Lặp lại với bộ lọc nhãn của agent.
5. Bấm robot nhỏ ở góc màn hình (điện thoại: trên thanh trên cùng) để mở **Chat thử**, chọn kênh Zalo hoặc bộ điều phối mặc định rồi hỏi cùng câu. So lại câu trả lời với chính sách, mở **Phiên mới** để thử độc lập. Đây là phiên kiểm tra riêng, không gửi câu trả lời cho khách. Lượt chat có thể phát sinh chi phí AI.

Nếu tìm đúng đoạn nhưng chat thử chưa ra kết quả, kiểm tra lại đối tượng, bộ điều phối, quyền tra tài liệu và nhãn của agent. Nếu chỉ tìm được bằng từ khóa, xem cảnh báo kho vector trên trang.

## Bổ sung nội dung tư vấn sản phẩm

Mở **Sản phẩm**, chọn dòng hàng theo mã cha, tên đồng bộ web và nhóm VTHH. Ghi rõ điểm khác biệt, cách chọn kích cỡ hoặc lưu ý sử dụng. Kiểm tra từng ảnh trước khi bật cho chatbot dùng. Ảnh mới đọc từ website mặc định tắt.

Khi cập nhật nhiều dòng, chọn **Import từ link (Excel/CSV)**. Tải tệp mẫu, giữ đúng các cột nhận diện và điền liên kết. Nếu mã cha dùng chung, giữ tên đồng bộ web cùng nhóm VTHH hoặc dùng SKU xác định duy nhất một dòng. Tệp XLSX hoặc CSV UTF-8 có giới hạn 10 MB và 2.000 dòng sản phẩm.

Đọc lại liên kết có thể thay nội dung web, tóm tắt và ảnh lấy từ trang cũ khi xử lý thành công. Ghi chú và ảnh tự tải lên được giữ. Theo dõi tiến trình, lọc **Dòng cần kiểm tra** rồi kiểm tra ảnh của từng nhóm. [Gợi ý sản phẩm](./recommendations.md) dùng thêm dữ liệu mua hàng và được cấu hình riêng.

## Bot đọc tài liệu thế nào

Agent Native hoặc Langflow có thể tra cứu qua công cụ `search_knowledge` khi được cấp quyền. Với tích hợp MCP ERP, công cụ này nằm cùng nhóm với các công cụ tra sản phẩm và đơn.

- Đầu vào: `query` (bắt buộc), `limit` (1-10, mặc định 5).
- Đầu ra: `passages[]` gồm `source` (tên tài liệu), `content`, `score`; nếu không
  có đoạn nào khớp thì `note = "no_matching_documents"`.
- Bot khách (agent token public) chỉ thấy tài liệu **Khách và nhân viên**. Bot
  nội bộ (token private) thấy cả tài liệu **Chỉ nhân viên**.
- Mô tả công cụ (đoạn văn bản agent đọc để biết khi nào tra) là prompt
  **"Tra tài liệu nghiệp vụ (search_knowledge)"** trong AI Engines → Prompt cho
  các tác vụ AI, sửa được, không hard-code. Mô tả của các công cụ khác nằm ở nhóm
  [Công cụ của bot](../usage/ai-engines.md#loi-dan-ve-cong-cu).

- **Nhãn chủ đề** (ví dụ `công nợ`, `bảo hành`): mỗi tài liệu có thể gắn tối đa
  20 nhãn khi thêm, bằng nút "Gắn nhãn" ở từng dòng của bảng tài liệu, hoặc
  trong "Cài đặt tài liệu". Nhãn được chuẩn hoá (chữ
  thường, Unicode NFC, một khoảng trắng) nên gõ "Công Nợ" hay "công nợ" là một.
  Khi lượt chat do một agent chuyên môn có nhãn trả lời (token quyền ký có
  `agent_key` và `knowledge_tags`), `search_knowledge` chỉ tra tài liệu mang ít
  nhất một nhãn đó. Agent không có nhãn tra mọi tài
  liệu tầng đó được đọc như trước. Nhãn đọc từ MySQL lúc tra, đổi nhãn có hiệu
  lực ngay, không cần nhúng lại. Ô "Chỉ tài liệu có nhãn" trong "Tra nhanh đoạn tài liệu" cho
  xem trước kết quả của một agent có các nhãn đó.

Với flow Langflow có danh sách công cụ lưu sẵn, kiểm tra node **MCP Tools** nếu thiếu `search_knowledge` hoặc vẫn thấy mô tả cũ.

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
đã cấu hình ở AI Engines → thẻ "Đọc tài liệu (Unstructured)": API URL (để trống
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
TXT/MD/CSV/HTML/XLSX vẫn đọc bằng thư viện nội bộ. Nút kiểm tra kết nối chỉ yêu cầu
liệt kê một job.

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

Trong **AI Engines → Đọc trang web (Firecrawl)**, nhập API key rồi bấm **Lưu**.
CQA mã hoá key theo tenant. Nút **Kiểm tra** xác thực key qua API xem số dư
credit, không chạy scrape. Khi nhập một link, Firecrawl có thể tính credit.

Mở **Tài liệu chatbot → Nhập từ link**, dán URL HTTP(S) công khai và chọn
**Ai được dùng**. Có thể nhập tiêu đề riêng. Nếu để trống, CQA lấy tiêu đề
trang từ Firecrawl hoặc dùng tên miền. Tài liệu lưu link gốc để mở lại khi cần.

Khóa này chỉ dùng để nhập link, cho tới khi Owner bật **Cho agent và trợ lý riêng tìm, đọc web khi làm việc được giao** hoặc **Cho trợ lý Hỏi CQA
tìm và đọc web** trên cùng thẻ: xem [Tìm trên web](./my-assistants.md#tim-tren-web) và
[Tra web trong khung chat](./app-chat.md#tra-web). Xóa khóa thì cả hai công tắc cũng tắt.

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

- **Tải tài liệu**: PDF (bản scan cần dịch vụ OCR), DOCX, XLSX, TXT,
  MD, CSV, HTML; tối đa 20 MB mỗi tệp. Kéo thả hoặc chọn nhiều tệp, rồi chọn
  "Ai được dùng". Ô **Nhãn cho lượt tải này** gắn cùng một bộ nhãn cho mọi tệp
  trong lượt đó, có thể bỏ trống. Tệp lỗi ở lại trong hộp thoại kèm lý do để tải
  lại; tệp đã gửi xong thì không gửi lần hai.
- **Tìm và lọc**: bấm vào ô số liệu để lọc theo trạng thái, tìm theo tên hoặc
  người thêm (không cần dấu), lọc theo nhãn. Tài liệu đã tắt chỉ đếm ở **Đã tắt**.
- **Nhập văn bản**: dán nội dung trực tiếp.
- **Nhập từ link**: đọc nội dung một trang công khai bằng Firecrawl.
- **Chat thử** (robot nhỏ ở góc màn hình) mở khung chat bên phải, giao diện Zalo hoặc Messenger. Khung này dùng bộ điều phối được chọn với quyền công cụ giới hạn ở tài liệu. Owner và Admin có thể thử thêm vai trò nhân viên.
- **Tra nhanh đoạn tài liệu**: tra trực tiếp các đoạn liên quan và xem điểm khớp. Chọn vai
  trò khách hàng hoặc nhân viên để kiểm tra phạm vi tài liệu.
- **Bật/tắt**: tắt thì bot không dùng nữa (xoá vector), bật lại thì lập chỉ mục lại.
- **Lưu trữ / Khôi phục**: xoá mềm. **Xoá vĩnh viễn** chỉ cho owner/admin và
  chỉ với tài liệu đã lưu trữ.
