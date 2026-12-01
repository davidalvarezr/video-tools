Feature: Keep only the French and English DTS audio
    As a user I want to drop the audio tracks I never listen to,
    so that my films take less space with no loss on my sound system.
    For French, then English, the first DTS track with the most channels is kept,
    a DTS-HD track being reduced to its DTS core. A language without DTS keeps its best track:
    the most channels, then the highest bitrate. A video without French or English audio keeps
    all its audio, so it is never silent.

    Scenario: The user keeps only the French and English DTS tracks
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | eng      | ac3   | 2        |
            | fre      | dts   | 6        |
            | ger      | dts   | 6        |
            | fre      | ac3   | 2        |
        And set the height to 720
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the program should generate a video file "film_720.mkv"
        And the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | dts   | 6        |

    Scenario: A language without DTS keeps its best track
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | ac3   | 2        |
            | fre      | ac3   | 6        |
            | ita      | ac3   | 6        |
        And set the height to 720
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | ac3   | 6        |

    Scenario: A video without French or English audio keeps all its audio
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | jpn      | ac3   | 6        |
            | kor      | ac3   | 2        |
        And set the height to 720
        And chose to keep only the French and English DTS audio
        When the user runs the program
        Then the output video should have the audio tracks:
            | language | codec | channels |
            | jpn      | ac3   | 6        |
            | kor      | ac3   | 2        |

    Scenario: The web app keeps only the French and English DTS tracks
        Given the user has a video "film.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | ger      | dts   | 6        |
            | fre      | dts   | 6        |
        And set the height to 720
        And chose to keep only the French and English DTS audio
        And the web app serves the work folder
        When the user adds the video to the queue in the web app
        Then the queue should show the video as done
        And the output video should have the audio tracks:
            | language | codec | channels |
            | eng      | dts   | 6        |
            | fre      | dts   | 6        |

    Scenario: The main languages keep the Japanese audio of an anime
        Given the user has a video "anime.mkv" made from "Sample_3_seconds_1080.mp4" with the audio tracks:
            | language | codec | channels |
            | jpn      | ac3   | 2        |
            | eng      | ac3   | 6        |
            | ger      | ac3   | 6        |
            | fre      | ac3   | 6        |
            | eng      | ac3   | 2        |
        And set the height to 720
        And chose to keep the main languages
        When the user runs the program
        Then the output video should have the audio tracks:
            | language | codec | channels |
            | jpn      | ac3   | 2        |
            | eng      | ac3   | 6        |
            | fre      | ac3   | 6        |
