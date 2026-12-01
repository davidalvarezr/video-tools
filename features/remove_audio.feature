Feature: Remove audio tracks only
    As a user I want to drop the audio tracks I never listen to from videos I already compressed,
    so that they take less space without encoding their video again.
    With only the French and English DTS audio chosen, and no height or compression, the video
    is copied as it is and only the audio tracks change. The web app lists the videos worth it,
    including the ones it already compressed.

    Scenario: Only the audio changes when no height or compression is chosen
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | eng      | ac3   | 2        |
            | fre      | dts   | 6        |
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the program should generate a video file "film_audio.mkv"
        And the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | dts   | 6        |
        And the output video should have the same video stream as the source

    Scenario: A video with no audio track to remove is refused
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | ac3   | 2        |
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the program should fail saying "no audio track to remove"

    Scenario: The web app proposes to remove audio tracks
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | ger      | dts   | 6        |
            | fre      | dts   | 6        |
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose to remove audio tracks from the video, keeping "eng dts 6ch, fre dts 6ch"
        When the user queues the video proposed to remove audio tracks
        Then the queue should show the video as done
        And the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | dts   | 6        |
        And the output video should have the same video stream as the source
        When the user analyses the work folder in the web app
        Then the web app should not propose to remove audio tracks from the video

    Scenario: A video already compressed is still worth removing audio
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | ger      | dts   | 6        |
            | fre      | dts   | 6        |
        And chose to replace the original
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        And the user queues the proposed video with its suggested settings
        And the user analyses the work folder in the web app
        Then the web app should not propose the video because "already encoded"
        And the web app should propose to remove audio tracks from the video, keeping "eng dts 6ch, fre dts 6ch"

    Scenario: Removing audio tracks does not hide a video worth compressing
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | ger      | dts   | 6        |
            | fre      | dts   | 6        |
        And chose to replace the original
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        And the user queues the video proposed to remove audio tracks
        And the user analyses the work folder in the web app
        Then the web app should propose the video to compress it on the GPU at cq 20
        And the web app should not propose to remove audio tracks from the video

    Scenario: The web app proposes the main languages of an anime
        Given the user has a video "anime.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | jpn      | ac3   | 2        |
            | eng      | ac3   | 6        |
            | ger      | ac3   | 6        |
            | fre      | ac3   | 6        |
        And the web app serves the work folder
        When the user analyses the work folder in the web app
        Then the web app should propose to remove audio tracks from the video for the main languages, keeping "jpn ac3 2ch, eng ac3 6ch, fre ac3 6ch"
        And the web app should propose to remove audio tracks from the video, keeping "eng ac3 6ch, fre ac3 6ch"
