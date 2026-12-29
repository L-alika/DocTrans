package com.doctrans.pdf.service;

import com.doctrans.pdf.domain.BatchTask;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.Proxy;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * 批量任务文件级并发：有界并行、同名串行、取消在文件边界生效。
 * 用 fake 转换服务记录实际并发，不跑真实 OCR。
 */
class BatchTaskServiceTest {

    /** 记录并发峰值的 fake 转换服务。 */
    static class FakeConvertService extends PdfConvertSimpleService {
        final AtomicInteger current = new AtomicInteger();
        final AtomicInteger maxConcurrent = new AtomicInteger();
        final AtomicInteger started = new AtomicInteger();
        volatile long sleepMs = 300;
        volatile CountDownLatch blockLatch;

        @Override
        public String resolveOutputPath(String sourcePath, String targetDir, String originalFileName,
                                        String outputMode, String filenamePrefix, String filenameSuffix,
                                        int folderCreateRule, int pdfNameSource, String outputFileName) {
            int dot = originalFileName.lastIndexOf('.');
            String base = dot < 0 ? originalFileName : originalFileName.substring(0, dot);
            return targetDir + File.separator + base + ".pdf";
        }

        @Override
        public void convertToDirectory(String sourcePath, String targetDir, String originalFileName,
                                       String outputMode, String filenamePrefix, String filenameSuffix,
                                       int folderCreateRule, int pdfNameSource, String outputFileName,
                                       String splitType, Integer splitStartPage, Integer splitEndPage)
                throws Exception {
            int now = current.incrementAndGet();
            maxConcurrent.accumulateAndGet(now, Math::max);
            started.incrementAndGet();
            try {
                CountDownLatch latch = blockLatch;
                if (latch != null) {
                    latch.await(10, TimeUnit.SECONDS);
                } else if (sleepMs > 0) {
                    Thread.sleep(sleepMs);
                }
            } finally {
                current.decrementAndGet();
            }
        }
    }

    private BatchTaskService newService(Path dataDir, FakeConvertService convert, int parallelism)
            throws Exception {
        BatchTaskService service = new BatchTaskService();
        setField(service, "dataDir", dataDir.toString());
        setField(service, "pdfConvertSimpleService", convert);
        setField(service, "batchFileParallelism", parallelism);
        IPdfConvertRecordService recordService = (IPdfConvertRecordService) Proxy.newProxyInstance(
                getClass().getClassLoader(), new Class<?>[]{IPdfConvertRecordService.class},
                (proxy, method, args) -> {
                    if (method.getReturnType() == int.class) {
                        return 1;
                    }
                    if (method.getReturnType() == boolean.class) {
                        return true;
                    }
                    return null;
                });
        setField(service, "pdfConvertRecordService", recordService);
        service.init();
        return service;
    }

    private static void setField(Object target, String name, Object value) throws Exception {
        Field f = target.getClass().getDeclaredField(name);
        f.setAccessible(true);
        f.set(target, value);
    }

    private static List<File> makeFiles(Path dir, String... names) throws Exception {
        Files.createDirectories(dir);
        List<File> files = new ArrayList<>();
        for (String name : names) {
            Path p = dir.resolve(name);
            Files.createDirectories(p.getParent());
            Files.write(p, "x".getBytes(StandardCharsets.UTF_8));
            files.add(p.toFile());
        }
        return files;
    }

    private static void awaitStatus(BatchTaskService service, String id, String status)
            throws Exception {
        long deadline = System.currentTimeMillis() + 15000;
        while (System.currentTimeMillis() < deadline) {
            if (status.equals(service.getTask(id).getStatus())) {
                return;
            }
            Thread.sleep(50);
        }
        throw new AssertionError("任务未在超时内到达状态 " + status
                + "，实际=" + service.getTask(id).getStatus());
    }

    @Test
    void filesRunWithBoundedParallelism(@TempDir Path tmp) throws Exception {
        FakeConvertService convert = new FakeConvertService();
        BatchTaskService service = newService(tmp.resolve("data"), convert, 2);
        try {
            List<File> files = makeFiles(tmp.resolve("in"),
                    "a.pdf", "b.pdf", "c.pdf", "d.pdf", "e.pdf", "f.pdf");
            BatchTask task = service.createTaskForFiles("t", tmp.resolve("in").toString(),
                    tmp.resolve("out").toString(), "double", null, null, 3, 0, 1, files);
            awaitStatus(service, task.getId(), "COMPLETED");
            assertEquals(2, convert.maxConcurrent.get(), "应达到且不超过文件级并发上限 2");
            for (BatchTask.FileItem item : service.getTask(task.getId()).getFiles()) {
                assertEquals("SUCCESS", item.getStatus());
            }
        } finally {
            service.shutdown();
        }
    }

    @Test
    void sameNameFilesAreSerialized(@TempDir Path tmp) throws Exception {
        FakeConvertService convert = new FakeConvertService();
        BatchTaskService service = newService(tmp.resolve("data"), convert, 3);
        try {
            List<File> files = makeFiles(tmp.resolve("in"),
                    "x/same.pdf", "y/same.pdf", "z/same.pdf");
            BatchTask task = service.createTaskForFiles("t", tmp.resolve("in").toString(),
                    tmp.resolve("out").toString(), "double", null, null, 3, 0, 1, files);
            awaitStatus(service, task.getId(), "COMPLETED");
            assertEquals(1, convert.maxConcurrent.get(), "同目标文件应串行，避免并发写同一输出路径");
        } finally {
            service.shutdown();
        }
    }

    @Test
    void sameTargetDifferentNamesAreSerialized(@TempDir Path tmp) throws Exception {
        FakeConvertService convert = new FakeConvertService();
        BatchTaskService service = newService(tmp.resolve("data"), convert, 3);
        try {
            // a.jpg 与 a.png 解析到同一 a.pdf，必须串行；b.jpg 目标不同可并行
            List<File> files = makeFiles(tmp.resolve("in"), "a.jpg", "a.png");
            BatchTask task = service.createTaskForFiles("t", tmp.resolve("in").toString(),
                    tmp.resolve("out").toString(), "double", null, null, 3, 0, 1, files);
            awaitStatus(service, task.getId(), "COMPLETED");
            assertEquals(1, convert.maxConcurrent.get(),
                    "不同源名解析到同一输出路径时应串行");
        } finally {
            service.shutdown();
        }
    }

    @Test
    void cancelStopsAtFileBoundary(@TempDir Path tmp) throws Exception {
        FakeConvertService convert = new FakeConvertService();
        convert.blockLatch = new CountDownLatch(1);
        BatchTaskService service = newService(tmp.resolve("data"), convert, 1);
        try {
            List<File> files = makeFiles(tmp.resolve("in"),
                    "a.pdf", "b.pdf", "c.pdf", "d.pdf");
            BatchTask task = service.createTaskForFiles("t", tmp.resolve("in").toString(),
                    tmp.resolve("out").toString(), "double", null, null, 3, 0, 1, files);
            long deadline = System.currentTimeMillis() + 10000;
            while (convert.started.get() < 1 && System.currentTimeMillis() < deadline) {
                Thread.sleep(20);
            }
            assertEquals(1, convert.started.get());
            service.cancelTask(task.getId());
            convert.blockLatch.countDown();
            // 在途文件跑完后停下：其余文件保持 PENDING，可继续续跑
            Thread.sleep(800);
            BatchTask after = service.getTask(task.getId());
            assertEquals("CANCELLED", after.getStatus());
            long pending = after.getFiles().stream()
                    .filter(f -> "PENDING".equals(f.getStatus())).count();
            long success = after.getFiles().stream()
                    .filter(f -> "SUCCESS".equals(f.getStatus())).count();
            assertEquals(1, success, "取消时在途文件应跑完");
            assertEquals(3, pending, "取消后不应再认领新文件");
            assertTrue(convert.started.get() == 1);
        } finally {
            convert.blockLatch.countDown();
            service.shutdown();
        }
    }

    @Test
    void parallelismClampedByOcrBudget(@TempDir Path tmp) throws Exception {
        FakeConvertService convert = new FakeConvertService();
        BatchTaskService service = newService(tmp.resolve("data"), convert, 99);
        try {
            assertTrue(service.fileParallelism() >= 1 && service.fileParallelism() <= 4);
        } finally {
            service.shutdown();
        }
    }
}
