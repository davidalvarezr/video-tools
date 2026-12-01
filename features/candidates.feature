Feature: Videos worth compressing
    As a user I want the web app to tell me which of my videos are worth compressing,
    so that I only spend time on the ones that get smaller.
    4K videos are fitted into 1920x1080 and compressed to H.265 on the GPU; 1080p videos
    in older codecs are compressed to H.265 on the GPU. Both use a constant quality of 20.
    A video is proposed when a sample encode with those settings says the result would be smaller.
    The analysis only runs when the user starts it, and remembers what it found.
    Scenarios are skipped when no NVENC-capable GPU is available.

    Scenario: A high-bitrate 1080p H.264 video is proposed
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose the video to compress it on the GPU at cq 20
        When the user queues the proposed video with its suggested settings
        Then the queue should show the video as done
        And the size of the result should be within 15% of the estimate

    Scenario: A video that would not get smaller is not proposed
        Given the user has a "low bitrate" video "low.mp4" made from "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should not propose the video because "would not be smaller"

    Scenario: A video already in HEVC is not proposed
        Given the user chose a video "Sample_3_seconds_1080_x265_crf22.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should not propose the video because "already efficient"

    Scenario: A 4K video is proposed for 1080p
        Given the user has a "4K" video "uhd.mp4" made from "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose the video to fit it in 1920x1080 and compress it on the GPU at cq 20
        When the user queues the proposed video with its suggested settings
        Then the queue should show the video as done
        And the output video should be 1920 by 1080 pixels

    Scenario: A wide 4K video keeps its shape and never gets taller
        Given the user has a "wide 4K" video "scope.mp4" made from "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose the video to fit it in 1920x1080 and compress it on the GPU at cq 20
        When the user queues the proposed video with its suggested settings
        Then the queue should show the video as done
        And the output video should be 1920 by 800 pixels

    Scenario: A 4K HDR10 video is proposed and stays HDR10
        Given the user has a "4K HDR10" video "hdr.mp4" made from "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose the video to fit it in 1920x1080 and compress it on the GPU at cq 20
        And the proposal should be flagged HDR
        When the user queues the proposed video with its suggested settings
        Then the queue should show the video as done
        And the output video should keep HDR10 in 10 bits

    Scenario: The analysis remembers what it found
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        And the user analyses the work folder in the web app
        Then the proposal should come from what the web app remembered

    Scenario: Opening the list does not start an analysis
        Given the user chose a video "Sample_3_seconds_1080.mp4"
        And the web app serves the work folder
        When the user opens the list of videos worth compressing in the web app
        Then no analysis should be running
