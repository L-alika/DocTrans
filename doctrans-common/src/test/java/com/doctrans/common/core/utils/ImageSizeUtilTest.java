package com.doctrans.common.core.utils;

import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import javax.imageio.ImageIO;
import java.awt.image.BufferedImage;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertNull;

class ImageSizeUtilTest {

    @TempDir
    Path tempDir;

    @Test
    void readsPngSizeFromHeader() throws Exception {
        File png = tempDir.resolve("page.png").toFile();
        ImageIO.write(new BufferedImage(123, 45, BufferedImage.TYPE_INT_RGB), "png", png);
        assertArrayEquals(new int[]{123, 45}, ImageSizeUtil.readSize(png));
    }

    @Test
    void returnsNullForUnsupportedContent() throws Exception {
        Path txt = tempDir.resolve("not-image.txt");
        Files.write(txt, "hello".getBytes(StandardCharsets.UTF_8));
        assertNull(ImageSizeUtil.readSize(txt.toFile()));
    }
}
