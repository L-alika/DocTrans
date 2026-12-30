import javax.swing.*;
import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.PrivateKey;
import java.security.Signature;
import java.security.spec.ECGenParameterSpec;
import java.security.spec.PKCS8EncodedKeySpec;
import java.text.SimpleDateFormat;
import java.util.Base64;
import java.util.Date;

/**
 * 格式转换工具 - 离线授权码生成器（ECDSA P-256 签名版）
 *
 * 用法:
 *   javac LicenseGenerator.java
 *   java LicenseGenerator keygen          # 首次：生成密钥对
 *   java LicenseGenerator <MAC> <天数>    # 发码，0=永久；无参数则交互输入
 *
 * 私钥保存在本目录 license-private.txt（已被 .gitignore 排除）：
 * 绝不要提交到仓库、不要发给用户、不要放进客户端安装包。私钥泄露等于
 * 任何人可伪造授权码，届时须重新生成密钥对并更新客户端公钥。
 * 公钥（license-public.txt）填入客户端配置
 * pdfutil.license.public-key / 环境变量 PDFUTIL_LICENSE_PUBLIC_KEY。
 */
public class LicenseGenerator {

    private static final Path PRIVATE_FILE = Paths.get("license-private.txt");
    private static final Path PUBLIC_FILE = Paths.get("license-public.txt");

    public static void main(String[] args) throws Exception {
        if (args.length == 1 && "--gui".equals(args[0])) {
            SwingUtilities.invokeAndWait(LicenseGenerator::openWindow);
            return;
        }
        if (args.length > 0 && "keygen".equals(args[0])) {
            keygen();
            return;
        }
        String mac;
        int days;
        if (args.length >= 2) {
            mac = args[0];
            try {
                days = Integer.parseInt(args[1]);
            } catch (NumberFormatException e) {
                System.err.println("错误: 天数必须是整数（0表示永久）");
                System.exit(1);
                return;
            }
        } else {
            BufferedReader reader = new BufferedReader(new InputStreamReader(System.in));
            System.out.print("请输入设备MAC地址 (XX-XX-XX-XX-XX-XX): ");
            String macLine = reader.readLine();
            mac = macLine == null ? "" : macLine.trim();
            System.out.print("请输入授权有效期 (天数，0表示永久): ");
            String dLine = reader.readLine();
            String d = dLine == null ? "" : dLine.trim();
            days = d.isEmpty() ? 0 : Integer.parseInt(d);
        }
        if (!mac.matches("^([0-9A-Fa-f]{2}[:-]){5}([0-9A-Fa-f]{2})$")) {
            System.err.println("错误: MAC地址格式不正确");
            System.exit(1);
        }
        mac = mac.replace(":", "-").toUpperCase().trim();
        if (days < 0) {
            System.err.println("错误: 天数不能为负数（0表示永久）");
            System.exit(1);
        }
        if (!Files.exists(PRIVATE_FILE)) {
            System.err.println("未找到私钥 " + PRIVATE_FILE + "，请先运行: java LicenseGenerator keygen");
            System.exit(1);
        }
        String code = sign(mac,days);
        System.out.println("MAC地址: " + mac);
        System.out.println("授权期限: " + (days > 0
                ? days + " 天（至 " + new SimpleDateFormat("yyyy-MM-dd").format(new Date(System.currentTimeMillis() + days * 86400000L)) + "）"
                : "永久授权"));
        System.out.println("========== 授权码 (请完整复制) ==========");
        System.out.println(code);
        System.out.println("长度: " + code.length() + " 字符");
    }

    private static String sign(String mac, int days) throws Exception {
        String privateKeyBase64 = new String(Files.readAllBytes(PRIVATE_FILE), StandardCharsets.UTF_8).trim();
        long bind = System.currentTimeMillis();
        long expire = days > 0 ? bind + days * 24L * 60 * 60 * 1000 : 0;
        String json = "{\"macAddress\":\"" + mac + "\",\"bindDate\":" + bind
                + ",\"expireDate\":" + expire + ",\"version\":2}";
        byte[] payload = json.getBytes(StandardCharsets.UTF_8);
        PrivateKey key = KeyFactory.getInstance("EC")
                .generatePrivate(new PKCS8EncodedKeySpec(Base64.getDecoder().decode(privateKeyBase64)));
        Signature signer = Signature.getInstance("SHA256withECDSA");
        signer.initSign(key);
        signer.update(payload);
        Base64.Encoder enc = Base64.getUrlEncoder().withoutPadding();
        return "V2." + enc.encodeToString(payload) + "." + enc.encodeToString(signer.sign());
    }

    private static final java.awt.Color RED = new java.awt.Color(0xB71E30);

    private static void openWindow() {
        if (!Files.exists(PRIVATE_FILE)) {
            if (Files.exists(PUBLIC_FILE) || System.getenv("PDFUTIL_LICENSE_PUBLIC_KEY") != null) {
                JOptionPane.showMessageDialog(null, "请恢复与已有公钥配套的 license-private.txt。\n" + PRIVATE_FILE.toAbsolutePath(),
                        "缺少原私钥", JOptionPane.ERROR_MESSAGE);
                return;
            }
            Object[] choices = {"取消", "首次创建密钥"};
            int answer = JOptionPane.showOptionDialog(null,
                    "当前目录没有签发密钥。\n以前发过码请取消，恢复原密钥。\n仅首次使用时创建，之后请备份密钥并用对应公钥重新打包。",
                    "档通 · 密钥设置", JOptionPane.DEFAULT_OPTION, JOptionPane.WARNING_MESSAGE,
                    null, choices, choices[0]);
            if (answer != 1) return;
            try {
                keygen();
            } catch (Exception error) {
                JOptionPane.showMessageDialog(null, "创建失败，请检查密钥目录和写入权限。");
                return;
            }
        }
        JFrame frame = new JFrame("档通 DocTrans · 授权码签发");
        frame.setDefaultCloseOperation(JFrame.EXIT_ON_CLOSE);
        frame.setContentPane(new JScrollPane(issuerPanel()));
        frame.pack();
        frame.setLocationRelativeTo(null);
        frame.setVisible(true);
    }

    static JPanel issuerPanel() {
        JPanel panel = new JPanel(new java.awt.GridBagLayout());
        panel.setBackground(java.awt.Color.WHITE);
        panel.setBorder(BorderFactory.createCompoundBorder(
                BorderFactory.createMatteBorder(5,0,0,0,RED),
                BorderFactory.createEmptyBorder(12,24,18,24)));
        JTextField address = new JTextField(25);
        JComboBox<String> duration = new JComboBox<>(new String[]{"30","90","180","365","永久"});
        duration.setEditable(true);
        JTextArea result = new JTextArea(6, 36);
        result.setLineWrap(true);
        result.setEditable(false);
        result.setBackground(new java.awt.Color(0xF8F7F5));
        JButton issue = new JButton("生成授权码");
        issue.setBackground(RED);
        issue.setForeground(java.awt.Color.WHITE);
        JButton copy = new JButton("复制授权码");
        copy.setEnabled(false);
        JLabel status = new JLabel("仅将授权码交给用户，请妥善保管私钥。");
        status.setForeground(RED);
        java.awt.GridBagConstraints c = new java.awt.GridBagConstraints();
        c.gridx = 0;
        c.fill = java.awt.GridBagConstraints.HORIZONTAL;
        c.weightx = 1;
        c.insets = new java.awt.Insets(5,0,5,0);
        for (JComponent item : new JComponent[]{new JLabel("设备 MAC 地址"), address,
                new JLabel("有效天数 · 可直接输入，0 表示永久"), duration, issue,
                new JScrollPane(result), copy, status}) {
            item.setFont(new java.awt.Font("Dialog", java.awt.Font.PLAIN, 15));
            if (item instanceof JButton || item == address || item == duration)
                item.setPreferredSize(new java.awt.Dimension(350,38));
            panel.add(item,c);
        }
        result.setFont(new java.awt.Font("Monospaced", java.awt.Font.PLAIN, 14));
        javax.swing.event.DocumentListener clear = new javax.swing.event.DocumentListener() {
            public void insertUpdate(javax.swing.event.DocumentEvent e) { reset(); }
            public void removeUpdate(javax.swing.event.DocumentEvent e) { reset(); }
            public void changedUpdate(javax.swing.event.DocumentEvent e) { reset(); }
            private void reset() {
                result.setText("");
                copy.setEnabled(false);
                status.setText(" ");
            }
        };
        address.getDocument().addDocumentListener(clear);
        ((JTextField)duration.getEditor().getEditorComponent()).getDocument().addDocumentListener(clear);
        issue.addActionListener(event -> {
            String mac = address.getText().trim().replace(':','-').toUpperCase(java.util.Locale.ROOT);
            if (!mac.matches("([A-F0-9]{2}-){5}[A-F0-9]{2}")) {
                status.setText("请检查 MAC 地址，例如 02-00-00-00-00-01");
                return;
            }
            String value = duration.getEditor().getItem().toString().trim();
            try {
                int days = "永久".equals(value) ? 0 : Integer.parseInt(value);
                if (days < 0) throw new NumberFormatException();
                result.setText(sign(mac,days));
                result.setCaretPosition(0);
                copy.setEnabled(true);
                status.setText(mac + "   ·   " + (days == 0 ? "永久授权" : days + " 天"));
            } catch (NumberFormatException invalid) {
                status.setText("请填写非负整数或选择永久");
            } catch (Exception error) {
                status.setText("签发失败，请检查原私钥文件及读取权限");
            }
        });
        copy.addActionListener(event -> {
            result.selectAll();
            try {
                java.awt.Toolkit.getDefaultToolkit().getSystemClipboard().setContents(
                        new java.awt.datatransfer.StringSelection(result.getText()), null);
                status.setText("授权码已复制");
            } catch (IllegalStateException busy) {
                status.setText("剪贴板忙，请按 Ctrl + C 复制");
            }
        });
        return panel;
    }

    private static void keygen() throws Exception {
        if (Files.exists(PRIVATE_FILE) || Files.exists(PUBLIC_FILE)) {
            System.err.println("密钥文件已存在，请核对目录: " + PRIVATE_FILE.toAbsolutePath().getParent()
                    + "，拒绝覆盖。确需轮换请先备份并移走旧文件，"
                    + "且已发出的授权码将随公钥更换失效。");
            System.exit(1);
        }
        KeyPairGenerator gen = KeyPairGenerator.getInstance("EC");
        gen.initialize(new ECGenParameterSpec("secp256r1"));
        KeyPair pair = gen.generateKeyPair();
        Files.write(PRIVATE_FILE, Base64.getEncoder().encodeToString(pair.getPrivate().getEncoded())
                .getBytes(StandardCharsets.UTF_8), java.nio.file.StandardOpenOption.CREATE_NEW);
        try {
            Files.setPosixFilePermissions(PRIVATE_FILE,
                    java.nio.file.attribute.PosixFilePermissions.fromString("rw-------"));
        } catch (Exception e) {
            System.out.println("提示: 当前系统无法自动收紧私钥文件权限，请手动限制为仅本人可读。");
        }
        String pub = Base64.getEncoder().encodeToString(pair.getPublic().getEncoded());
        Files.write(PUBLIC_FILE, pub.getBytes(StandardCharsets.UTF_8), java.nio.file.StandardOpenOption.CREATE_NEW);
        System.out.println("密钥对已生成:");
        System.out.println("  私钥: " + PRIVATE_FILE.toAbsolutePath() + "（妥善保管，绝不入库/外发）");
        System.out.println("  公钥: " + PUBLIC_FILE.toAbsolutePath());
        System.out.println("请把公钥填入客户端配置 pdfutil.license.public-key"
                + " 或环境变量 PDFUTIL_LICENSE_PUBLIC_KEY 后重新打包。");
        System.out.println(pub);
    }
}
