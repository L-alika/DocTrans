package com.doctrans.common.utils;

import com.doctrans.common.storage.MinioStorageService;
import java.nio.file.Path;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;
import static org.junit.jupiter.api.Assertions.assertEquals;

class DocTransPathsTest {
    @Test
    void oldBucketReferencesResolveInsideNewDesktopStorage(@TempDir Path data) throws Exception {
        String previous = System.setProperty("doctrans.data.root", data.toString());
        try {
            MinioStorageService storage = new MinioStorageService();
            assertEquals(data.toRealPath().resolve("storage/doctrans-raw/docs/a.pdf"),
                    storage.getLocalFile("pdfutil-raw", "docs/a.pdf").toPath());
        } finally {
            if (previous == null) System.clearProperty("doctrans.data.root");
            else System.setProperty("doctrans.data.root", previous);
        }
    }
}
